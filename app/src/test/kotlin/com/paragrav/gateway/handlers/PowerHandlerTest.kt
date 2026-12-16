package com.paragrav.gateway.handlers

import com.paragrav.core.WakeLockHolder
import org.json.JSONObject
import org.junit.Test
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

/**
 * Pure-JVM unit tests for [PowerHandler]: action validation (400 on unknown action),
 * tag length & cardinality caps, timeout clamping via [WakeLockHolder.clampTimeout],
 * and concurrency safety with zero leaked leases.
 */
class PowerHandlerTest {

    private var passed = 0

    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (if (expected == null) actual != null else expected != actual) {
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

    @Throws(Exception::class)
    private fun testInvalidActionsAndTagLengthValidation() {
        val holder = WakeLockHolder()
        try {
            val handler = PowerHandler(holder)

            // Unknown actions MUST be rejected with 400 and NEVER acquire a lease
            val badActions = arrayOf("unknown", "drop", "", "   ", "acquire_forever")
            for (bad in badActions) {
                val req = JSONObject()
                req.put("action", bad)
                req.put("tag", "t1")
                val resp = handler.handle(req)
                assertFalse("bad action '$bad' ok=false", resp.getBoolean("ok"))
                assertEq("bad action '$bad' status=400", 400, resp.getInt("status"))
                assertFalse("bad action did not acquire lease", holder.isHeld())
            }

            // Oversized tag (> MAX_TAG_LENGTH) rejected with 400
            val longTag = "a".repeat(PowerHandler.MAX_TAG_LENGTH + 1)
            val tooLongReq = JSONObject()
            tooLongReq.put("action", "acquire")
            tooLongReq.put("tag", longTag)
            val tooLongResp = handler.handle(tooLongReq)
            assertFalse("oversized tag rejected", tooLongResp.getBoolean("ok"))
            assertEq("oversized tag status=400", 400, tooLongResp.getInt("status"))
            assertFalse("oversized tag did not acquire lease", holder.isHeld())

            // Exact MAX_TAG_LENGTH succeeds
            val exactMaxTag = longTag.substring(0, PowerHandler.MAX_TAG_LENGTH)
            val exactReq = JSONObject()
            exactReq.put("action", "acquire")
            exactReq.put("tag", exactMaxTag)
            exactReq.put("timeout_ms", 10L) // below MIN -> clamped to MIN_LEASE_TIMEOUT_MS
            val exactResp = handler.handle(exactReq)
            assertTrue("exact max tag length accepted", exactResp.getBoolean("ok"))
            assertTrue("exact max tag held", exactResp.getBoolean("held"))
            assertEq(
                "tiny timeout clamped to MIN_LEASE_TIMEOUT_MS",
                WakeLockHolder.MIN_LEASE_TIMEOUT_MS,
                exactResp.getLong("timeout_ms"),
            )

            // Huge timeout clamped to MAX_LEASE_TIMEOUT_MS
            val hugeReq = JSONObject()
            hugeReq.put("action", "acquire")
            hugeReq.put("tag", exactMaxTag)
            hugeReq.put("timeout_ms", 999_999_999L)
            val hugeResp = handler.handle(hugeReq)
            assertTrue("huge timeout accepted", hugeResp.getBoolean("ok"))
            assertEq(
                "huge timeout clamped to MAX_LEASE_TIMEOUT_MS",
                WakeLockHolder.MAX_LEASE_TIMEOUT_MS,
                hugeResp.getLong("timeout_ms"),
            )

            // Status & release
            val statusResp = handler.handle(JSONObject().put("action", "status").put("tag", exactMaxTag))
            assertTrue("status ok", statusResp.getBoolean("ok"))
            assertTrue("status held=true", statusResp.getBoolean("held"))

            val relResp = handler.handle(JSONObject().put("action", "release").put("tag", exactMaxTag))
            assertTrue("release ok", relResp.getBoolean("ok"))
            assertFalse("release held=false", relResp.getBoolean("held"))
            assertFalse("holder released cleanly", holder.isHeld())
        } finally {
            holder.shutdown()
        }
    }

    @Throws(Exception::class)
    private fun testTagCardinalityCap() {
        val holder = WakeLockHolder()
        try {
            val handler = PowerHandler(holder)

            for (i in 0 until PowerHandler.MAX_ACTIVE_TAGS) {
                val r = handler.handle(
                    JSONObject()
                        .put("action", "acquire")
                        .put("tag", "tag-$i")
                        .put("timeout_ms", 60_000L),
                )
                assertTrue("acquire tag-$i ok", r.getBoolean("ok"))
                assertTrue("acquire tag-$i held", r.getBoolean("held"))
            }
            assertEq("active tag count == MAX_ACTIVE_TAGS", PowerHandler.MAX_ACTIVE_TAGS, handler.getActiveTagCount())

            // Renewing an existing tag while at cap MUST succeed
            val renewResp = handler.handle(
                JSONObject()
                    .put("action", "acquire")
                    .put("tag", "tag-0")
                    .put("timeout_ms", 60_000L),
            )
            assertTrue("renew existing tag at cap succeeds", renewResp.getBoolean("ok"))

            // Adding a 65th distinct tag MUST be rejected with 400
            val overflowResp = handler.handle(
                JSONObject()
                    .put("action", "acquire")
                    .put("tag", "tag-overflow")
                    .put("timeout_ms", 60_000L),
            )
            assertFalse("65th tag rejected", overflowResp.getBoolean("ok"))
            assertEq("65th tag status=400", 400, overflowResp.getInt("status"))
            assertFalse("overflow tag not leased", holder.hasLease("${WakeLockHolder.LEASE_DAEMON_TASK}:tag-overflow"))

            // Releasing one tag frees a slot for a new tag
            handler.handle(JSONObject().put("action", "release").put("tag", "tag-0"))
            val retryResp = handler.handle(
                JSONObject()
                    .put("action", "acquire")
                    .put("tag", "tag-overflow")
                    .put("timeout_ms", 60_000L),
            )
            assertTrue("new tag accepted after releasing 1 slot", retryResp.getBoolean("ok"))
            assertTrue("new tag held", retryResp.getBoolean("held"))

            handler.releaseAll()
            assertEq("0 active tags after releaseAll", 0, handler.getActiveTagCount())
            assertFalse("holder completely released after releaseAll", holder.isHeld())
        } finally {
            holder.shutdown()
        }
    }

    @Throws(Exception::class)
    private fun testConcurrencySafety() {
        val holder = WakeLockHolder()
        try {
            val handler = PowerHandler(holder)
            val threadCount = 8
            val iterations = 100
            val startGate = CountDownLatch(1)
            val failure = AtomicReference<Throwable>()
            val threads = ArrayList<Thread>()

            for (t in 0 until threadCount) {
                val tid = t
                val worker = Thread(
                    {
                        try {
                            startGate.await(5, TimeUnit.SECONDS)
                            for (i in 0 until iterations) {
                                val tag = "conc-${(tid + i) % 12}"
                                handler.handle(
                                    JSONObject()
                                        .put("action", "acquire")
                                        .put("tag", tag)
                                        .put("timeout_ms", 5_000L),
                                )
                                handler.handle(
                                    JSONObject()
                                        .put("action", "status")
                                        .put("tag", tag),
                                )
                                if ((i and 3) == 0) {
                                    handler.cleanupUnheld()
                                }
                                handler.handle(
                                    JSONObject()
                                        .put("action", "release")
                                        .put("tag", tag),
                                )
                            }
                        } catch (err: Throwable) {
                            failure.compareAndSet(null, err)
                        }
                    },
                    "PowerHandlerConc-$tid",
                )
                threads.add(worker)
                worker.start()
            }

            startGate.countDown()
            for (worker in threads) {
                worker.join(10_000)
                assertFalse("worker finished", worker.isAlive)
            }
            val err = failure.get()
            if (err != null) {
                throw AssertionError("Concurrent PowerHandler failure", err)
            }
            handler.releaseAll()
            assertEq("0 active tags after concurrent stress + releaseAll", 0, handler.getActiveTagCount())
            assertEq("0 active leases in holder after releaseAll", 0, holder.getActiveLeaseCount())
            assertFalse("holder not held after releaseAll", holder.isHeld())
        } finally {
            holder.shutdown()
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testInvalidActionsAndTagLengthValidation()
        testTagCardinalityCap()
        testConcurrencySafety()
        println("PowerHandlerTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            PowerHandlerTest().runSuite()
        }
    }
}
