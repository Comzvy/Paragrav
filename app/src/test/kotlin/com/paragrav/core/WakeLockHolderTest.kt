package com.paragrav.core

import org.junit.Test
import java.util.concurrent.atomic.AtomicInteger

/**
 * Pure-JVM unit tests for [WakeLockHolder] reference-counted leasing,
 * rolling pulse leases, automatic safety timeout expiration, and shutdown cleanup.
 */
class WakeLockHolderTest {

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

    private class FakeBackend : WakeLockHolder.LockBackend {
        var held = false
        var acquireCalls = 0
        var releaseCalls = 0
        var lastTimeoutMs = 0L

        override fun acquire(timeoutMs: Long) {
            held = true
            acquireCalls++
            lastTimeoutMs = timeoutMs
        }

        override fun release() {
            if (held) {
                held = false
                releaseCalls++
            }
        }

        override fun isHeld(): Boolean = held
    }

    private class FakeClock : WakeLockHolder.Clock {
        var now = 1_000_000L

        override fun nowMs(): Long = now

        fun advance(deltaMs: Long) {
            now += deltaMs
        }
    }

    private fun testIdleByDefaultAndRefCountedLeases() {
        val backend = FakeBackend()
        val clock = FakeClock()
        val holder = WakeLockHolder(backend, clock, false)
        val streamIdleNotifications = AtomicInteger(0)
        holder.setBackgroundStreamingListener(WakeLockHolder.BackgroundStreamingListener {
            streamIdleNotifications.incrementAndGet()
        })

        // Never held when idle on startup
        assertFalse("idle initially", holder.isHeld())
        assertEq("0 active leases initially", 0, holder.getActiveLeaseCount())
        assertFalse("no background work initially", holder.hasActiveBackgroundWork())
        assertFalse("no streaming work initially", holder.hasActiveStreamingWork())

        // Overlapping same-tag acquires increment refCount and stay held until last release
        holder.acquireLease(WakeLockHolder.LEASE_AI_STREAM, 60_000L)
        assertTrue("held after 1st acquire", holder.isHeld())
        assertEq("backend acquired once", 1, backend.acquireCalls)
        assertEq("bounded timeout passed to backend", 60_000L, backend.lastTimeoutMs)
        assertTrue("background work active", holder.hasActiveBackgroundWork())
        assertTrue("streaming work active", holder.hasActiveStreamingWork())

        holder.acquireLease(WakeLockHolder.LEASE_AI_STREAM, 60_000L)
        assertEq("refCount == 2", 2, holder.getActiveLeaseCount())
        assertEq("single tag entry", 1, holder.getActiveTagCount())

        holder.releaseLease(WakeLockHolder.LEASE_AI_STREAM)
        assertTrue("still held while 2nd stream active", holder.isHeld())
        assertEq("refCount == 1", 1, holder.getActiveLeaseCount())
        assertEq("not idle yet", 0, streamIdleNotifications.get())

        holder.releaseLease(WakeLockHolder.LEASE_AI_STREAM)
        assertFalse("released when last stream ends", holder.isHeld())
        assertEq("backend released once", 1, backend.releaseCalls)
        assertEq("streaming idle listener fired", 1, streamIdleNotifications.get())
        assertFalse("streaming work false after release", holder.hasActiveStreamingWork())
    }

    private fun testForegroundVsBackgroundAndPulseLease() {
        val backend = FakeBackend()
        val clock = FakeClock()
        val holder = WakeLockHolder(backend, clock, false)

        holder.pulseLease(WakeLockHolder.LEASE_FOREGROUND, 300_000L)
        holder.pulseLease(WakeLockHolder.LEASE_FOREGROUND, 300_000L)
        assertTrue("held in foreground", holder.isHeld())
        assertEq("pulseLease does not inflate refCount", 1, holder.getActiveLeaseCount())
        assertFalse("foreground alone is not background work", holder.hasActiveBackgroundWork())

        holder.pulseLease(WakeLockHolder.LEASE_TUNNEL_ACTIVITY, 20_000L)
        assertTrue("tunnel activity counts as background work", holder.hasActiveBackgroundWork())
        assertTrue("tunnel activity counts as streaming work", holder.hasActiveStreamingWork())

        // App moves to background: foreground released, tunnel activity still alive
        holder.releaseLease(WakeLockHolder.LEASE_FOREGROUND)
        assertTrue("still held for active tunnel", holder.isHeld())
        assertTrue("background work remains true", holder.hasActiveBackgroundWork())

        // Tunnel goes silent for 20s -> safety timeout expires and releases hardware lock!
        clock.advance(20_001L)
        holder.pruneExpired()
        assertFalse("released automatically after tunnel idle expiry", holder.isHeld())
        assertEq("0 active leases after expiry", 0, holder.getActiveLeaseCount())
        assertFalse("no background work after expiry", holder.hasActiveBackgroundWork())
    }

    private fun testSafetyTimeoutClampingAndLeakedLeaseExpiry() {
        assertEq(
            "zero timeout -> default",
            WakeLockHolder.DEFAULT_LEASE_TIMEOUT_MS,
            WakeLockHolder.clampTimeout(0L)
        )
        assertEq(
            "negative timeout -> default",
            WakeLockHolder.DEFAULT_LEASE_TIMEOUT_MS,
            WakeLockHolder.clampTimeout(-500L)
        )
        assertEq(
            "tiny timeout -> min",
            WakeLockHolder.MIN_LEASE_TIMEOUT_MS,
            WakeLockHolder.clampTimeout(10L)
        )
        assertEq(
            "huge timeout -> max",
            WakeLockHolder.MAX_LEASE_TIMEOUT_MS,
            WakeLockHolder.clampTimeout(999_999_999L)
        )

        val backend = FakeBackend()
        val clock = FakeClock()
        val holder = WakeLockHolder(backend, clock, false)

        // Simulate a leaked lease that is never released explicitly
        holder.acquireLease("leaked-task", 5_000L)
        assertTrue("held before deadline", holder.isHeld())
        clock.advance(4_999L)
        assertTrue("still held 1ms before deadline", holder.isHeld())
        clock.advance(1L)
        assertFalse("expired at exact deadline without release", holder.isHeld())
        assertEq("backend released on expiry", 1, backend.releaseCalls)

        // Shutdown releases active locks and rejects subsequent acquires
        holder.acquireLease(WakeLockHolder.LEASE_VOICE, 30_000L)
        assertTrue("held before shutdown", holder.isHeld())
        holder.shutdown()
        assertFalse("released on shutdown", holder.isHeld())
        holder.acquireLease(WakeLockHolder.LEASE_AI_STREAM, 30_000L)
        assertFalse("acquire ignored after shutdown", holder.isHeld())
    }

    private fun testStreamingIdleCallbackAcrossAllMethods() {
        val triggers = arrayOf(
            "isHeld",
            "getActiveLeaseCount",
            "getActiveTagCount",
            "hasLease",
            "hasActiveBackgroundWork",
            "hasActiveStreamingWork",
            "acquireLease",
            "pulseLease"
        )
        for (trigger in triggers) {
            val backend = FakeBackend()
            val clock = FakeClock()
            val holder = WakeLockHolder(backend, clock, false)
            val idleCount = AtomicInteger(0)
            holder.setBackgroundStreamingListener(WakeLockHolder.BackgroundStreamingListener {
                idleCount.incrementAndGet()
            })

            holder.pulseLease(WakeLockHolder.LEASE_TUNNEL_ACTIVITY, 10_000L)
            assertEq("$trigger: streaming active initially", 0, idleCount.get())
            clock.advance(10_001L)

            when (trigger) {
                "isHeld" -> assertFalse("isHeld sees expiry", holder.isHeld())
                "getActiveLeaseCount" -> assertEq("getActiveLeaseCount sees expiry", 0, holder.getActiveLeaseCount())
                "getActiveTagCount" -> assertEq("getActiveTagCount sees expiry", 0, holder.getActiveTagCount())
                "hasLease" -> assertFalse("hasLease sees expiry", holder.hasLease(WakeLockHolder.LEASE_TUNNEL_ACTIVITY))
                "hasActiveBackgroundWork" -> assertFalse("hasActiveBackgroundWork sees expiry", holder.hasActiveBackgroundWork())
                "hasActiveStreamingWork" -> assertFalse("hasActiveStreamingWork sees expiry", holder.hasActiveStreamingWork())
                "acquireLease" -> holder.acquireLease(WakeLockHolder.LEASE_FOREGROUND, 30_000L)
                "pulseLease" -> holder.pulseLease(WakeLockHolder.LEASE_FOREGROUND, 30_000L)
            }

            assertEq("$trigger: onStreamingBecameIdle fired once", 1, idleCount.get())
            holder.isHeld()
            holder.hasActiveStreamingWork()
            holder.pruneExpired()
            assertEq("$trigger: onStreamingBecameIdle not double-fired", 1, idleCount.get())
        }
    }

    private fun testMonotonicClockTunnelTimeoutAndUnconditionalRelease() {
        assertEq(
            "TUNNEL_ACTIVITY_LEASE_TIMEOUT_MS raised to 90s",
            90_000L,
            WakeLockHolder.TUNNEL_ACTIVITY_LEASE_TIMEOUT_MS
        )

        val t1 = WakeLockHolder.monotonicNowMs()
        val t2 = WakeLockHolder.monotonicNowMs()
        assertTrue("monotonicNowMs is non-decreasing", t2 >= t1)

        val rawReleaseCalls = AtomicInteger(0)
        val splitBackend = object : WakeLockHolder.LockBackend {
            var cpuHeld = false
            var wifiHeld = false

            override fun acquire(timeoutMs: Long) {
                cpuHeld = true
                wifiHeld = true
            }

            override fun release() {
                rawReleaseCalls.incrementAndGet()
                cpuHeld = false
                wifiHeld = false
            }

            override fun isHeld(): Boolean = cpuHeld && wifiHeld
        }
        val clock = FakeClock()
        val holder = WakeLockHolder(splitBackend, clock, false)
        holder.acquireLease("split-test", 5_000L)
        holder.releaseAll()
        assertEq("backend.release called unconditionally", 1, rawReleaseCalls.get())

        val schedBackend = FakeBackend()
        val autoHolder = WakeLockHolder(schedBackend, clock, true)
        try {
            autoHolder.acquireLease("sched-a", 60_000L)
            val afterAcquire = autoHolder.getScheduleCount()
            assertEq("scheduled once on acquire", 1, afterAcquire)
            autoHolder.isHeld()
            autoHolder.getActiveLeaseCount()
            autoHolder.getActiveTagCount()
            autoHolder.hasActiveBackgroundWork()
            autoHolder.hasActiveStreamingWork()
            assertEq("read queries do not reschedule expiry task", afterAcquire, autoHolder.getScheduleCount())

            autoHolder.acquireLease("sched-b", 10_000L)
            assertEq("shorter lease triggers single reschedule", 2, autoHolder.getScheduleCount())
        } finally {
            autoHolder.shutdown()
        }
    }

    @Test
    fun runSuite() {
        passed = 0
        testIdleByDefaultAndRefCountedLeases()
        testForegroundVsBackgroundAndPulseLease()
        testSafetyTimeoutClampingAndLeakedLeaseExpiry()
        testStreamingIdleCallbackAcrossAllMethods()
        testMonotonicClockTunnelTimeoutAndUnconditionalRelease()
        println("WakeLockHolderTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic
        fun main(args: Array<String>) {
            WakeLockHolderTest().runSuite()
        }
    }
}
