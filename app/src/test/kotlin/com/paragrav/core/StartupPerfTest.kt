package com.paragrav.core

import com.paragrav.browser.CdpConfigSeeder
import com.paragrav.browser.CdpLoopbackProxyCore
import com.paragrav.ui.splash.SplashAnim31
import com.paragrav.ui.splash.SplashController
import com.paragrav.ui.webview.LocalAssetServer
import com.paragrav.util.AtomicFileWriter
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.net.InetAddress
import java.net.ServerSocket
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import java.util.concurrent.locks.ReentrantLock
import kotlin.concurrent.withLock

/**
 * Pure-JVM + JUnit 4 unit tests for Paragrav startup performance optimizations:
 * - [LocalAssetServer.CoreReadyGatedInputStream] parallel streaming + final-byte ready gate
 * - [CoreRuntimeState] launch/ready/error push notifications, waiters, and post-first-paint tasks
 * - [CoreReadyProbe] adaptive backoff and fast loopback TCP pre-check
 * - [AtomicFileWriter.writeTextIfChanged] warm-boot fsync avoidance
 * - Snappy [SplashController] and [SplashAnim31] transition budgets
 */
class StartupPerfTest {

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

    private fun testCoreReadyGatedStreamStreamsPrefixImmediatelyAndGatesFinalByte() {
        val payload = "console.log('parallel-stream-payload-0123456789');\n"
        val payloadBytes = payload.toByteArray(StandardCharsets.UTF_8)
        val gateEntered = CountDownLatch(1)
        val releaseGate = CountDownLatch(1)
        val streamedBeforeGate = AtomicInteger(0)
        val finalReadDone = CountDownLatch(1)
        val readError = AtomicReference<Throwable?>(null)
        val collected = ByteArrayOutputStream()
        val preloadFailures = AtomicInteger(0)

        val gated = LocalAssetServer.CoreReadyGatedInputStream(
            delegate = ByteArrayInputStream(payloadBytes),
            totalBytes = payloadBytes.size.toLong(),
            awaitReady = {
                gateEntered.countDown()
                if (releaseGate.await(5, TimeUnit.SECONDS)) {
                    CoreRuntimeState.ReadyWaitOutcome.READY
                } else {
                    CoreRuntimeState.ReadyWaitOutcome.TIMED_OUT
                }
            },
            onCloseWake = { releaseGate.countDown() },
            onPreloadFailed = { preloadFailures.incrementAndGet() },
        )

        val reader = Thread {
            try {
                val buf = ByteArray(16)
                while (true) {
                    val n = gated.read(buf)
                    if (n == -1) break
                    collected.write(buf, 0, n)
                    if (gateEntered.count > 0L) {
                        streamedBeforeGate.addAndGet(n)
                    }
                }
            } catch (t: Throwable) {
                readError.set(t)
            } finally {
                finalReadDone.countDown()
            }
        }
        reader.start()

        assertTrue("stream reached final-byte gate promptly", gateEntered.await(3, TimeUnit.SECONDS))
        assertEq(
            "streamed exactly N-1 bytes before waiting on core ready",
            payloadBytes.size - 1,
            collected.size(),
        )
        assertFalse("reader stays blocked before final byte until core ready", finalReadDone.count == 0L)

        releaseGate.countDown()
        assertTrue("reader finishes cleanly once core ready", finalReadDone.await(3, TimeUnit.SECONDS))
        assertEq("no read error", null, readError.get())
        assertEq(
            "exact payload delivered byte-for-byte",
            payload,
            String(collected.toByteArray(), StandardCharsets.UTF_8),
        )
        gated.close()
        assertEq("successful stream close never reports preload failure", 0, preloadFailures.get())

        // Exact Content-Length read (no trailing -1 read) followed by close() must not report failure
        val exactLenFailures = AtomicInteger(0)
        val exactStream = LocalAssetServer.CoreReadyGatedInputStream(
            delegate = ByteArrayInputStream(payloadBytes),
            totalBytes = payloadBytes.size.toLong(),
            awaitReady = { CoreRuntimeState.ReadyWaitOutcome.READY },
            onCloseWake = {},
            onPreloadFailed = { exactLenFailures.incrementAndGet() },
        )
        val exactBuf = ByteArray(payloadBytes.size)
        var off = 0
        while (off < payloadBytes.size) {
            val n = exactStream.read(exactBuf, off, payloadBytes.size - off)
            assertTrue("exact-length chunk read > 0", n > 0)
            off += n
        }
        exactStream.close()
        assertEq("exact Content-Length close never reports preload failure", 0, exactLenFailures.get())
    }

    private fun testCoreReadyGatedStreamAbortsCleanlyOnCoreErrorOrClose() {
        val payloadBytes = "const x = 1;".toByteArray(StandardCharsets.UTF_8)

        // 1. Fatal error aborts stream instead of delivering truncated JS and notifies preload failure once
        val abortFailureCount = AtomicInteger(0)
        val abortedStream = LocalAssetServer.CoreReadyGatedInputStream(
            delegate = ByteArrayInputStream(payloadBytes),
            totalBytes = payloadBytes.size.toLong(),
            awaitReady = { CoreRuntimeState.ReadyWaitOutcome.ABORTED },
            onCloseWake = {},
            onPreloadFailed = { abortFailureCount.incrementAndGet() },
        )
        var threwIo = false
        try {
            val buf = ByteArray(64)
            while (abortedStream.read(buf) != -1) {
                // drain until gate
            }
        } catch (_: IOException) {
            threwIo = true
        } finally {
            abortedStream.close()
        }
        assertTrue("ABORTED outcome throws IOException to prevent truncated JS execution", threwIo)
        assertEq("ABORTED stream invokes onPreloadFailed exactly once", 1, abortFailureCount.get())

        // 2. Closing stream wakes waiter immediately and notifies preload failure once
        val gateEntered = CountDownLatch(1)
        val woke = AtomicBoolean(false)
        val closeFailureCount = AtomicInteger(0)
        val waitLock = ReentrantLock()
        val waitCond = waitLock.newCondition()
        val closeStream = LocalAssetServer.CoreReadyGatedInputStream(
            delegate = ByteArrayInputStream(payloadBytes),
            totalBytes = payloadBytes.size.toLong(),
            awaitReady = { isCancelled ->
                gateEntered.countDown()
                waitLock.withLock {
                    val deadline = System.currentTimeMillis() + 5000L
                    while (!isCancelled() && System.currentTimeMillis() < deadline) {
                        waitCond.await(50L, TimeUnit.MILLISECONDS)
                    }
                }
                if (isCancelled()) CoreRuntimeState.ReadyWaitOutcome.ABORTED else CoreRuntimeState.ReadyWaitOutcome.TIMED_OUT
            },
            onCloseWake = {
                woke.set(true)
                waitLock.withLock { waitCond.signalAll() }
            },
            onPreloadFailed = { closeFailureCount.incrementAndGet() },
        )
        val finished = CountDownLatch(1)
        val sawIoOnClose = AtomicBoolean(false)
        val reader = Thread {
            try {
                val buf = ByteArray(64)
                while (closeStream.read(buf) != -1) {
                    // drain
                }
            } catch (_: IOException) {
                sawIoOnClose.set(true)
            } finally {
                finished.countDown()
            }
        }
        reader.start()
        assertTrue("close test reached gate", gateEntered.await(3, TimeUnit.SECONDS))
        closeStream.close()
        assertTrue("close woke waiting thread promptly", finished.await(3, TimeUnit.SECONDS))
        assertTrue("onCloseWake invoked", woke.get())
        assertTrue("closed stream threw IOException", sawIoOnClose.get())
        assertEq("early-closed stream invokes onPreloadFailed exactly once", 1, closeFailureCount.get())
    }

    private fun testCoreRuntimeStatePushNotificationsAndWaiters() {
        CoreRuntimeState.markStopped()
        CoreRuntimeState.resetFirstUiPaintForSession()

        val events = AtomicInteger(0)
        val listener = CoreRuntimeState.StateListener { events.incrementAndGet() }
        CoreRuntimeState.addStateListener(listener)
        try {
            val prevLaunchGen = CoreRuntimeState.launchGeneration
            CoreRuntimeState.markCoreLaunched(45257)
            val launchGen = CoreRuntimeState.launchGeneration
            assertEq("launchGeneration incremented", prevLaunchGen + 1, launchGen)
            assertEq("httpsPort published", 45257, CoreRuntimeState.httpsPort)
            assertTrue("mainBundle gated while launched & not yet ready", LocalAssetServer.shouldGateMainBundleForCoreReady("/generated/main.js"))
            assertFalse("css never gated", LocalAssetServer.shouldGateMainBundleForCoreReady("/compiled_tailwind.css"))

            val outcomeRef = AtomicReference<CoreRuntimeState.ReadyWaitOutcome?>(null)
            val done = CountDownLatch(1)
            val waiter = Thread {
                outcomeRef.set(
                    CoreRuntimeState.awaitReadyForLaunchGeneration(launchGen, 5000L) { false },
                )
                done.countDown()
            }
            waiter.start()
            Thread.sleep(20L)
            assertFalse("waiter stays parked until ready", done.count == 0L)

            CoreRuntimeState.markCoreReady("https://127.0.0.1:45257/?csrf_token=test")
            assertTrue("waiter woke immediately on markCoreReady", done.await(2, TimeUnit.SECONDS))
            assertEq("waiter received READY", CoreRuntimeState.ReadyWaitOutcome.READY, outcomeRef.get())
            assertFalse("mainBundle ungated once core is ready", LocalAssetServer.shouldGateMainBundleForCoreReady("/generated/main.js"))
            assertTrue("state listener fired for launch and ready", events.get() >= 2)

            // Deferred post-first-paint tasks execute only after markFirstUiPaintCompleted()
            val deferredRuns = AtomicInteger(0)
            CoreRuntimeState.runAfterFirstPaint { deferredRuns.incrementAndGet() }
            assertEq("deferred task held before first paint", 0, deferredRuns.get())
            CoreRuntimeState.markFirstUiPaintCompleted()
            assertEq("deferred task ran on first paint", 1, deferredRuns.get())
            CoreRuntimeState.runAfterFirstPaint { deferredRuns.incrementAndGet() }
            assertEq("late post-first-paint task runs immediately", 2, deferredRuns.get())

            // Error aborts waiter immediately
            CoreRuntimeState.markCoreLaunched(45257)
            val errGen = CoreRuntimeState.launchGeneration
            val errOutcome = AtomicReference<CoreRuntimeState.ReadyWaitOutcome?>(null)
            val errDone = CountDownLatch(1)
            Thread {
                errOutcome.set(
                    CoreRuntimeState.awaitReadyForLaunchGeneration(errGen, 5000L) { false },
                )
                errDone.countDown()
            }.start()
            Thread.sleep(20L)
            CoreRuntimeState.markCoreError("simulated launch failure", false)
            assertTrue("waiter woke immediately on fatal error", errDone.await(2, TimeUnit.SECONDS))
            assertEq("waiter received ABORTED on error", CoreRuntimeState.ReadyWaitOutcome.ABORTED, errOutcome.get())
            assertEq("fatal error clears activeLaunchGeneration", 0, CoreRuntimeState.activeLaunchGeneration)
        } finally {
            CoreRuntimeState.removeStateListener(listener)
            CoreRuntimeState.markStopped()
            CoreRuntimeState.resetFirstUiPaintForSession()
        }
    }

    private fun testMarkStoppedRestartingAndPreloadErrorRecovery() {
        CoreRuntimeState.markStopped()
        val events = AtomicInteger(0)
        val listener = CoreRuntimeState.StateListener { events.incrementAndGet() }
        CoreRuntimeState.addStateListener(listener)
        try {
            // 1. markStopped() clears activeLaunchGeneration & immediately aborts a 60s waiter (no hang)
            CoreRuntimeState.markCoreLaunched(45257)
            val stoppedGen = CoreRuntimeState.activeLaunchGeneration
            assertTrue("activeLaunchGeneration positive after launch", stoppedGen > 0)
            assertEq("resolveMainBundleGateLaunchGen matches active gen", stoppedGen, LocalAssetServer.resolveMainBundleGateLaunchGen("/generated/main.js"))

            val stopOutcome = AtomicReference<CoreRuntimeState.ReadyWaitOutcome?>(null)
            val stopDone = CountDownLatch(1)
            Thread {
                stopOutcome.set(
                    CoreRuntimeState.awaitReadyForLaunchGeneration(stoppedGen, 60_000L) { false },
                )
                stopDone.countDown()
            }.start()
            Thread.sleep(20L)
            assertFalse("waiter parked before markStopped", stopDone.count == 0L)

            CoreRuntimeState.markStopped()
            assertTrue("markStopped wakes 60s waiter promptly", stopDone.await(2, TimeUnit.SECONDS))
            assertEq("markStopped returns ABORTED", CoreRuntimeState.ReadyWaitOutcome.ABORTED, stopOutcome.get())
            assertEq("markStopped clears activeLaunchGeneration", 0, CoreRuntimeState.activeLaunchGeneration)
            assertTrue("historical launchGeneration stays positive after stop", CoreRuntimeState.launchGeneration >= stoppedGen)
            assertFalse("stopped state never gates main.js", LocalAssetServer.shouldGateMainBundleForCoreReady("/generated/main.js"))
            assertEq(
                "stale launchGen fast-aborts after markStopped",
                CoreRuntimeState.ReadyWaitOutcome.ABORTED,
                CoreRuntimeState.awaitReadyForLaunchGeneration(stoppedGen, 60_000L) { false },
            )

            // 2. markCoreRestarting() clears activeLaunchGeneration & aborts waiter immediately
            CoreRuntimeState.markCoreLaunched(45257)
            val restartGen = CoreRuntimeState.activeLaunchGeneration
            val restartOutcome = AtomicReference<CoreRuntimeState.ReadyWaitOutcome?>(null)
            val restartDone = CountDownLatch(1)
            Thread {
                restartOutcome.set(
                    CoreRuntimeState.awaitReadyForLaunchGeneration(restartGen, 60_000L) { false },
                )
                restartDone.countDown()
            }.start()
            Thread.sleep(20L)
            CoreRuntimeState.markCoreRestarting()
            assertTrue("markCoreRestarting wakes waiter promptly", restartDone.await(2, TimeUnit.SECONDS))
            assertEq("markCoreRestarting returns ABORTED", CoreRuntimeState.ReadyWaitOutcome.ABORTED, restartOutcome.get())
            assertEq("markCoreRestarting clears activeLaunchGeneration", 0, CoreRuntimeState.activeLaunchGeneration)
            assertFalse("restarting state never gates main.js", LocalAssetServer.shouldGateMainBundleForCoreReady("/generated/main.js"))

            // 3. Transient crash error (isRestarting=true) clears activeLaunchGeneration
            CoreRuntimeState.markCoreLaunched(45257)
            CoreRuntimeState.markCoreError("transient crash", true)
            assertEq("transient crash clears activeLaunchGeneration", 0, CoreRuntimeState.activeLaunchGeneration)
            assertFalse("transient crash never gates main.js", LocalAssetServer.shouldGateMainBundleForCoreReady("/generated/main.js"))

            // 4. Preload stream failure before ready is recorded & consumed once on ready
            CoreRuntimeState.markCoreLaunched(45257)
            val preloadGen = CoreRuntimeState.activeLaunchGeneration
            val eventsBeforeFail = events.get()
            CoreRuntimeState.markPreloadFailed(preloadGen)
            assertEq("preload failure recorded for active gen", preloadGen, CoreRuntimeState.failedPreloadLaunchGeneration)
            assertTrue("markPreloadFailed notifies UI listeners", events.get() > eventsBeforeFail)
            CoreRuntimeState.markCoreReady("https://127.0.0.1:45257/?csrf_token=test")
            assertEq("activeLaunchGeneration preserved on ready", preloadGen, CoreRuntimeState.activeLaunchGeneration)
            assertTrue("consumePreloadFailed returns true on first check", CoreRuntimeState.consumePreloadFailed(preloadGen))
            assertFalse("consumePreloadFailed returns false once consumed", CoreRuntimeState.consumePreloadFailed(preloadGen))

            // 5. Late preload stream failure arriving AFTER markCoreReady still triggers listener for recovery
            val eventsBeforeLateFail = events.get()
            CoreRuntimeState.markPreloadFailed(preloadGen)
            assertTrue("late preload failure still wakes listeners", events.get() > eventsBeforeLateFail)
            assertTrue("late preload failure consumable for recovery", CoreRuntimeState.consumePreloadFailed(preloadGen))

            // 6. Stale preload failure for superseded/stopped generation is ignored
            CoreRuntimeState.markStopped()
            CoreRuntimeState.markPreloadFailed(preloadGen)
            assertEq("stale preload failure ignored when stopped", 0, CoreRuntimeState.failedPreloadLaunchGeneration)
        } finally {
            CoreRuntimeState.removeStateListener(listener)
            CoreRuntimeState.markStopped()
        }
    }

    private fun testCdpProxyRejectsStartAfterStop() {
        val dir = createTempDir("agy-cdp-stop-race-")
        val filesDir = File(dir, "files").apply { mkdirs() }
        val cacheDir = File(dir, "cache").apply { mkdirs() }
        try {
            // Stop before start (simulates cleanupCoreResources winning race before AgyCdpStarter runs)
            val preStopped = CdpLoopbackProxyCore(
                filesDir,
                cacheDir,
                0,
                CdpLoopbackProxyCore.BackendResolver { -1 },
            )
            preStopped.stop()
            assertEq("start after stop returns -1", -1, preStopped.start())
            assertEq("port stays -1 after refused start", -1, preStopped.getPort())
            val agyActivePortFile = File(CdpConfigSeeder.getBrowserUserDataDir(filesDir), "DevToolsActivePort")
            val chromeActivePortFile = File(CdpConfigSeeder.getChromeUserDataDir(filesDir), "DevToolsActivePort")
            assertFalse("agy DevToolsActivePort not written when start runs after stop", agyActivePortFile.exists())
            assertFalse("chrome DevToolsActivePort not written when start runs after stop", chromeActivePortFile.exists())

            // Normal start -> stop -> second start also rejected and port file stays removed
            val normal = CdpLoopbackProxyCore(
                filesDir,
                cacheDir,
                0,
                CdpLoopbackProxyCore.BackendResolver { -1 },
            )
            val boundPort = normal.start()
            assertTrue("normal CDP start binds port", boundPort > 0)
            assertTrue("agy DevToolsActivePort written on normal start", agyActivePortFile.exists())
            assertTrue("chrome DevToolsActivePort written on normal start", chromeActivePortFile.exists())
            normal.stop()
            assertFalse("agy DevToolsActivePort removed on stop", agyActivePortFile.exists())
            assertFalse("chrome DevToolsActivePort removed on stop", chromeActivePortFile.exists())
            assertEq("second start after stop returns -1", -1, normal.start())
            assertFalse("agy DevToolsActivePort stays absent after refused restart", agyActivePortFile.exists())
            assertFalse("chrome DevToolsActivePort stays absent after refused restart", chromeActivePortFile.exists())
        } finally {
            dir.deleteRecursively()
        }
    }

    private fun testCoreReadyProbeAdaptiveBackoffAndTcpPrecheck() {
        assertEq("fast phase at 0ms", CoreReadyProbe.FAST_RETRY_SLEEP_MS, CoreReadyProbe.computeRetrySleepMs(0L))
        assertEq(
            "fast phase before threshold",
            CoreReadyProbe.FAST_RETRY_SLEEP_MS,
            CoreReadyProbe.computeRetrySleepMs(CoreReadyProbe.FAST_PHASE_MS - 1L),
        )
        assertEq(
            "slow phase at threshold",
            CoreReadyProbe.SLOW_RETRY_SLEEP_MS,
            CoreReadyProbe.computeRetrySleepMs(CoreReadyProbe.FAST_PHASE_MS),
        )
        assertTrue(
            "fast retry interval tighter than legacy 60ms",
            CoreReadyProbe.FAST_RETRY_SLEEP_MS in 10L..25L,
        )

        val loopback = InetAddress.getByName("127.0.0.1")
        val boundPort: Int
        ServerSocket(0, 1, loopback).use { ss ->
            boundPort = ss.localPort
            assertTrue("open loopback socket detected as listening", CoreReadyProbe.isLoopbackPortListening(boundPort))
        }
        assertFalse("closed loopback socket returns false quickly", CoreReadyProbe.isLoopbackPortListening(boundPort))
        assertFalse("invalid port 0 returns false", CoreReadyProbe.isLoopbackPortListening(0))
    }

    private fun createTempDir(prefix: String): File {
        val candidates = arrayOf(
            System.getProperty("java.io.tmpdir"),
            System.getenv("TMPDIR"),
            System.getenv("PREFIX")?.let { "$it/tmp" },
            System.getenv("HOME")?.let { "$it/tmp" },
            System.getProperty("user.dir"),
        )
        for (dir in candidates) {
            if (!dir.isNullOrEmpty()) {
                val f = File(dir)
                if (f.isDirectory && f.canWrite()) {
                    return Files.createTempDirectory(f.toPath(), prefix).toFile()
                }
            }
        }
        return Files.createTempDirectory(prefix).toFile()
    }

    private fun testAtomicFileWriterSkipsUnchangedWrites() {
        val dir = createTempDir("agy-startup-perf-")
        try {
            val target = File(dir, "resolv.conf")
            val content = "options timeout:1 attempts:1 rotate\nnameserver 1.1.1.1\n"
            assertTrue("first write writes file", AtomicFileWriter.writeTextIfChanged(target, content))
            assertTrue("target exists", target.isFile)
            val fixedMtime = 1_700_000_000_000L
            target.setLastModified(fixedMtime)

            assertFalse("identical second write skipped", AtomicFileWriter.writeTextIfChanged(target, content))
            assertEq("mtime preserved when skipped", fixedMtime, target.lastModified())

            val updated = "options timeout:1 attempts:1 rotate\nnameserver 8.8.8.8\n"
            assertTrue("changed content rewrites file", AtomicFileWriter.writeTextIfChanged(target, updated))
            assertEq(
                "updated content persisted",
                updated,
                String(Files.readAllBytes(target.toPath()), StandardCharsets.UTF_8),
            )
        } finally {
            File(dir, "resolv.conf").delete()
            File(dir, "resolv.conf.tmp").delete()
            dir.delete()
        }
    }

    private fun testSnappySplashAndSupervisorBudgets() {
        assertTrue(
            "SplashController dismiss duration is snappy (<=160ms)",
            SplashController.DISMISS_DURATION_MS in 100L..160L,
        )
        assertTrue(
            "SplashAnim31 OS crossfade is snappy (<=150ms)",
            SplashAnim31.EXIT_DURATION_MS in 80L..150L,
        )
        assertTrue(
            "CoreProcessSupervisor alive confirm delay is tight (<=40ms)",
            CoreProcessSupervisor.READY_CONFIRM_ALIVE_DELAY_MS in 15L..40L,
        )
    }

    @Test
    fun runSuite() {
        passed = 0
        testCoreReadyGatedStreamStreamsPrefixImmediatelyAndGatesFinalByte()
        testCoreReadyGatedStreamAbortsCleanlyOnCoreErrorOrClose()
        testCoreRuntimeStatePushNotificationsAndWaiters()
        testMarkStoppedRestartingAndPreloadErrorRecovery()
        testCdpProxyRejectsStartAfterStop()
        testCoreReadyProbeAdaptiveBackoffAndTcpPrecheck()
        testAtomicFileWriterSkipsUnchangedWrites()
        testSnappySplashAndSupervisorBudgets()
        println("StartupPerfTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            StartupPerfTest().runSuite()
        }
    }
}
