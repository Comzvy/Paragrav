package com.paragrav.voice

import android.speech.tts.TextToSpeech
import com.paragrav.ui.MainActivity
import org.junit.Test
import java.util.concurrent.atomic.AtomicInteger

/**
 * Pure-JVM unit tests for [VoiceBridge] lifecycle teardown idempotency,
 * exception-resilient resource cleanup, TTS init generation race guarding, and
 * transcript preview helpers.
 */
class VoiceBridgeTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) {
            throw AssertionError("$label: expected <$expected> but got <$actual>")
        }
        passed++
    }

    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) {
            throw AssertionError("$label: expected true")
        }
        passed++
    }

    private fun assertFalse(label: String, cond: Boolean) {
        if (cond) {
            throw AssertionError("$label: expected false")
        }
        passed++
    }

    private fun testNullSafeIdempotentShutdown() {
        // Calling shutdownInternal repeatedly with no active recognizer or TTS must be safe and idempotent.
        VoiceBridge.appendSegment("hello")
        assertEq("preview before shutdown", "hello", VoiceBridge.buildCombinedPreview(""))

        val genBefore = VoiceBridge.getTtsGenerationForTest()
        VoiceBridge.shutdownInternal()
        assertEq("transcript cleared by shutdown", "", VoiceBridge.buildCombinedPreview(""))
        assertFalse("ttsReady false after shutdown", VoiceBridge.isTtsReadyForTest())
        assertTrue("ttsGeneration advanced on shutdown", VoiceBridge.getTtsGenerationForTest() > genBefore)

        // Second shutdown is a clean no-op without throwing.
        VoiceBridge.shutdownInternal()
        assertFalse("ttsReady still false after second shutdown", VoiceBridge.isTtsReadyForTest())
    }

    private fun testReleaseQuietlyRunsSecondEvenIfFirstThrows() {
        val firstCalls = AtomicInteger(0)
        val secondCalls = AtomicInteger(0)

        VoiceBridge.releaseQuietly(
            Runnable {
                firstCalls.incrementAndGet()
                throw RuntimeException("simulated stop/cancel failure")
            },
            Runnable {
                secondCalls.incrementAndGet()
            }
        )

        assertEq("first called once", 1, firstCalls.get())
        assertEq("second still called after first threw", 1, secondCalls.get())

        // Second throwing must also be swallowed cleanly.
        VoiceBridge.releaseQuietly(
            null,
            Runnable {
                secondCalls.incrementAndGet()
                throw RuntimeException("simulated destroy/shutdown failure")
            }
        )
        assertEq("second exception swallowed", 2, secondCalls.get())
    }

    private fun testStaleTtsInitIgnoredAfterShutdown() {
        VoiceBridge.seedPendingTtsForTest("queued speech", "en-US")
        val staleGen = VoiceBridge.getTtsGenerationForTest()

        // Activity destroys before TTS onInit fires.
        VoiceBridge.shutdownInternal()

        // Late onInit callback with the stale generation must be rejected and leave ttsReady=false.
        val accepted = VoiceBridge.onTtsInitResult(staleGen, TextToSpeech.SUCCESS, null)
        assertFalse("stale onInit after shutdown rejected", accepted)
        assertFalse("ttsReady remains false after stale onInit", VoiceBridge.isTtsReadyForTest())

        // Failed onInit with current generation cleans up and returns false.
        VoiceBridge.seedPendingTtsForTest("queued speech", "en-US")
        val failingGen = VoiceBridge.getTtsGenerationForTest()
        val failedOk = VoiceBridge.onTtsInitResult(failingGen, TextToSpeech.ERROR, null)
        assertFalse("ERROR onInit rejected", failedOk)
        assertFalse("ttsReady false after ERROR onInit", VoiceBridge.isTtsReadyForTest())
        assertTrue("generation incremented on ERROR cleanup", VoiceBridge.getTtsGenerationForTest() > failingGen)
    }

    private fun testTranscriptPreviewHelpers() {
        VoiceBridge.shutdownInternal()
        VoiceBridge.appendSegment("  first ")
        VoiceBridge.appendSegment("second")
        VoiceBridge.appendSegment("")
        VoiceBridge.appendSegment(null)
        assertEq(
            "combined preview with partial", "first second third",
            VoiceBridge.buildCombinedPreview(" third ")
        )
        assertEq(
            "combined preview empty partial", "first second",
            VoiceBridge.buildCombinedPreview("")
        )
        VoiceBridge.shutdownInternal()
        assertEq("preview with only partial", "solo", VoiceBridge.buildCombinedPreview(" solo "))
    }

    private fun testTtsUtteranceLeaseReleaseAndStaleUtteranceGuard() {
        val sttEnded = AtomicInteger(0)
        val ttsEnded = AtomicInteger(0)
        val prev = VoiceBridge.setLeaseCallbacksForTest(
            object : VoiceBridge.VoiceLeaseCallbacks {
                override fun onSttEnded(activity: MainActivity?) {
                    sttEnded.incrementAndGet()
                }

                override fun onTtsEnded() {
                    ttsEnded.incrementAndGet()
                }
            }
        )
        try {
            VoiceBridge.seedActiveUtteranceForTest("agy-tts-2")
            // Flushed earlier utterance callback must NOT clear newer utterance's lease
            assertFalse("stale utterance ignored", VoiceBridge.onTtsUtteranceFinished("agy-tts-1"))
            assertEq("ttsEnded not fired for stale utterance", 0, ttsEnded.get())

            // Matching utterance fires onTtsEnded once; duplicate callback is a no-op
            assertTrue("active utterance completes", VoiceBridge.onTtsUtteranceFinished("agy-tts-2"))
            assertEq("ttsEnded fired once", 1, ttsEnded.get())
            assertFalse("duplicate utterance callback ignored", VoiceBridge.onTtsUtteranceFinished("agy-tts-2"))
            assertEq("ttsEnded still 1", 1, ttsEnded.get())

            // shutdownInternal notifies both TTS and STT ended cleanly
            VoiceBridge.shutdownInternal()
            assertEq("shutdown notified ttsEnded", 2, ttsEnded.get())
            assertEq("shutdown notified sttEnded", 1, sttEnded.get())
        } finally {
            VoiceBridge.setLeaseCallbacksForTest(prev)
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testNullSafeIdempotentShutdown()
        testReleaseQuietlyRunsSecondEvenIfFirstThrows()
        testStaleTtsInitIgnoredAfterShutdown()
        testTranscriptPreviewHelpers()
        testTtsUtteranceLeaseReleaseAndStaleUtteranceGuard()
        println("VoiceBridgeTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            VoiceBridgeTest().runSuite()
        }
    }
}
