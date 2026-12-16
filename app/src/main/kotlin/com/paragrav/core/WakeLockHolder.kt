package com.paragrav.core

import android.content.Context
import android.net.wifi.WifiManager
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import java.util.concurrent.Executors
import java.util.concurrent.ScheduledExecutorService
import java.util.concurrent.ScheduledFuture
import java.util.concurrent.ThreadFactory
import java.util.concurrent.TimeUnit

/**
 * Thread-safe, lease-based adaptive holder for Android's `PARTIAL_WAKE_LOCK`
 * and `WIFI_MODE_FULL_HIGH_PERF` lock.
 *
 * Rather than holding CPU and high-performance Wi-Fi locks permanently while
 * the app is idle in the background, callers acquire bounded named leases
 * ([acquireLease] / [pulseLease]) for active foreground usage, streaming/proxy
 * requests, Voice Mode, Remote Desktop, or autonomous daemon tasks, and release
 * them as soon as work finishes. Every lease carries a finite safety timeout so
 * a leaked lease can never drain battery indefinitely.
 */
class WakeLockHolder internal constructor(
    private var backend: LockBackend?,
    clock: Clock?,
    private val autoScheduleExpiry: Boolean
) {

    internal interface LockBackend {
        fun acquire(timeoutMs: Long)
        fun release()
        fun isHeld(): Boolean
    }

    internal interface Clock {
        fun nowMs(): Long
    }

    fun interface BackgroundStreamingListener {
        fun onStreamingBecameIdle()
    }

    private class LeaseEntry(
        var refCount: Int,
        var expiresAtMs: Long
    )

    private val clock: Clock = clock ?: SYSTEM_CLOCK
    private val leases = HashMap<String, LeaseEntry>()

    private var expiryExecutor: ScheduledExecutorService? = null
    private var pendingExpiryTask: ScheduledFuture<*>? = null
    private var scheduledExpiryTargetMs: Long = Long.MIN_VALUE
    private var expiryScheduleSeq: Long = 0L
    private var scheduleCount: Int = 0
    private var acquiredUntilMs: Long = Long.MIN_VALUE
    private var streamingWasActive: Boolean = false
    private var shutdown: Boolean = false

    @Volatile
    private var streamingIdleListener: BackgroundStreamingListener? = null

    constructor() : this(null, SYSTEM_CLOCK, true)

    fun setBackgroundStreamingListener(listener: BackgroundStreamingListener?) {
        this.streamingIdleListener = listener
    }

    /** Binds the Android PowerManager/WifiManager backend without acquiring locks immediately. */
    @Synchronized
    fun bind(context: Context?) {
        if (shutdown || context == null) return
        if (backend == null) {
            backend = AndroidLockBackend(context.applicationContext)
        }
        syncBackendLocked(clock.nowMs())
    }

    /**
     * Backwards-compatible helper: binds the Android context and acquires a bounded
     * startup lease instead of an unbounded permanent lock.
     */
    fun acquire(context: Context?) {
        bind(context)
        acquireLease(LEASE_CORE_STARTUP, STARTUP_LEASE_TIMEOUT_MS)
    }

    /** Acquires a reference-counted lease with [DEFAULT_LEASE_TIMEOUT_MS]. */
    fun acquireLease(tag: String?) {
        acquireLease(tag, DEFAULT_LEASE_TIMEOUT_MS)
    }

    /**
     * Acquires a reference-counted lease for `tag` bounded by `timeoutMs`.
     * Concurrent acquires for the same tag increment its reference count and extend
     * its deadline; the underlying hardware locks stay held until all leases are
     * released or expire.
     */
    fun acquireLease(tag: String?, timeoutMs: Long) {
        val key = normalizeTag(tag)
        val clamped = clampTimeout(timeoutMs)
        var notifyIdle = false
        synchronized(this) {
            if (shutdown) return
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            val deadline = now + clamped
            val existing = leases[key]
            if (existing == null) {
                leases[key] = LeaseEntry(1, deadline)
            } else {
                existing.refCount++
                if (deadline > existing.expiresAtMs) {
                    existing.expiresAtMs = deadline
                }
            }
            syncBackendLocked(now)
            notifyIdle = updateStreamingStateLocked()
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
    }

    /**
     * Renews (or creates) a single rolling activity lease for `tag` without
     * growing its reference count. Used for active tunnel traffic where idle silence
     * naturally expires the lease after `timeoutMs`.
     */
    fun pulseLease(tag: String?, timeoutMs: Long) {
        val key = normalizeTag(tag)
        val clamped = clampTimeout(timeoutMs)
        var notifyIdle = false
        synchronized(this) {
            if (shutdown) return
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            val deadline = now + clamped
            val existing = leases[key]
            if (existing == null) {
                leases[key] = LeaseEntry(1, deadline)
            } else {
                if (existing.refCount < 1) {
                    existing.refCount = 1
                }
                if (deadline > existing.expiresAtMs) {
                    existing.expiresAtMs = deadline
                }
            }
            syncBackendLocked(now)
            notifyIdle = updateStreamingStateLocked()
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
    }

    /**
     * Releases one reference of the named lease. When no active leases remain,
     * both `PARTIAL_WAKE_LOCK` and `WIFI_MODE_FULL_HIGH_PERF` are
     * released immediately.
     */
    fun releaseLease(tag: String?) {
        val key = normalizeTag(tag)
        var notifyIdle = false
        synchronized(this) {
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            val existing = leases[key]
            if (existing != null) {
                existing.refCount--
                if (existing.refCount <= 0) {
                    leases.remove(key)
                }
            }
            syncBackendLocked(now)
            notifyIdle = updateStreamingStateLocked()
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
    }

    /** Forces immediate release of all active leases and hardware locks. */
    fun releaseAll() {
        var notifyIdle = false
        synchronized(this) {
            leases.clear()
            cancelExpiryTaskLocked()
            releaseBackendLocked()
            notifyIdle = updateStreamingStateLocked()
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
    }

    /** Backwards-compatible alias for [releaseAll]. */
    fun release() {
        releaseAll()
    }

    /** Releases all locks and shuts down the background expiry timer thread. */
    fun shutdown() {
        val toShutdown: ScheduledExecutorService?
        synchronized(this) {
            shutdown = true
            leases.clear()
            streamingWasActive = false
            cancelExpiryTaskLocked()
            releaseBackendLocked()
            toShutdown = expiryExecutor
            expiryExecutor = null
        }
        if (toShutdown != null) {
            try {
                toShutdown.shutdownNow()
            } catch (_: Throwable) {
            }
        }
    }

    /** Removes any leases whose deadlines have passed and updates hardware locks. */
    fun pruneExpired() {
        var notifyIdle = false
        synchronized(this) {
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            syncBackendLocked(now)
            notifyIdle = updateStreamingStateLocked()
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
    }

    fun isHeld(): Boolean {
        val held: Boolean
        val notifyIdle: Boolean
        synchronized(this) {
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            syncBackendLocked(now)
            notifyIdle = updateStreamingStateLocked()
            val b = backend
            held = leases.isNotEmpty() && (b == null || b.isHeld())
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
        return held
    }

    fun getActiveLeaseCount(): Int {
        var total = 0
        val notifyIdle: Boolean
        synchronized(this) {
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            syncBackendLocked(now)
            notifyIdle = updateStreamingStateLocked()
            for (entry in leases.values) {
                total += entry.refCount
            }
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
        return total
    }

    fun getActiveTagCount(): Int {
        val count: Int
        val notifyIdle: Boolean
        synchronized(this) {
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            syncBackendLocked(now)
            notifyIdle = updateStreamingStateLocked()
            count = leases.size
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
        return count
    }

    fun hasLease(tag: String?): Boolean {
        val key = normalizeTag(tag)
        val present: Boolean
        val notifyIdle: Boolean
        synchronized(this) {
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            syncBackendLocked(now)
            notifyIdle = updateStreamingStateLocked()
            present = leases.containsKey(key)
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
        return present
    }

    /** Returns true if any active non-foreground lease is currently held. */
    fun hasActiveBackgroundWork(): Boolean {
        var active = false
        val notifyIdle: Boolean
        synchronized(this) {
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            syncBackendLocked(now)
            notifyIdle = updateStreamingStateLocked()
            for (tag in leases.keys) {
                if (LEASE_FOREGROUND != tag) {
                    active = true
                    break
                }
            }
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
        return active
    }

    /** Returns true if an active AI/proxy/sidecar stream lease is currently held. */
    fun hasActiveStreamingWork(): Boolean {
        val active: Boolean
        val notifyIdle: Boolean
        synchronized(this) {
            val now = clock.nowMs()
            pruneExpiredLocked(now)
            syncBackendLocked(now)
            active = hasActiveStreamingLeaseLocked()
            notifyIdle = updateStreamingStateLocked()
        }
        if (notifyIdle) {
            notifyStreamingIdle()
        }
        return active
    }

    private fun updateStreamingStateLocked(): Boolean {
        val nowActive = hasActiveStreamingLeaseLocked()
        val becameIdle = streamingWasActive && !nowActive
        streamingWasActive = nowActive
        return becameIdle
    }

    private fun hasActiveStreamingLeaseLocked(): Boolean {
        return leases.containsKey(LEASE_AI_STREAM)
            || leases.containsKey(LEASE_TUNNEL_ACTIVITY)
            || leases.containsKey(LEASE_SIDECAR_SSE)
            || leases.containsKey(LEASE_GATEWAY_REQUEST)
    }

    private fun pruneExpiredLocked(now: Long) {
        if (leases.isEmpty()) return
        val it = leases.entries.iterator()
        while (it.hasNext()) {
            val lease = it.next().value
            if (lease.refCount <= 0 || lease.expiresAtMs <= now) {
                it.remove()
            }
        }
    }

    private fun syncBackendLocked(now: Long) {
        if (leases.isEmpty()) {
            cancelExpiryTaskLocked()
            releaseBackendLocked()
            return
        }

        var earliestExpiry = Long.MAX_VALUE
        var latestExpiry = now
        for (entry in leases.values) {
            if (entry.expiresAtMs < earliestExpiry) {
                earliestExpiry = entry.expiresAtMs
            }
            if (entry.expiresAtMs > latestExpiry) {
                latestExpiry = entry.expiresAtMs
            }
        }

        val maxRemainingMs = maxOf(MIN_LEASE_TIMEOUT_MS, latestExpiry - now)
        val b = backend
        if (b != null && (!b.isHeld() || latestExpiry > acquiredUntilMs)) {
            b.acquire(maxRemainingMs)
            acquiredUntilMs = latestExpiry
        }

        if (autoScheduleExpiry && !shutdown) {
            val task = pendingExpiryTask
            if (task == null || task.isDone || earliestExpiry != scheduledExpiryTargetMs) {
                val delayMs = maxOf(1L, earliestExpiry - now) + EXPIRY_SWEEP_SLACK_MS
                scheduleExpiryLocked(delayMs, earliestExpiry)
            }
        }
    }

    private fun releaseBackendLocked() {
        acquiredUntilMs = Long.MIN_VALUE
        backend?.release()
    }

    private fun scheduleExpiryLocked(delayMs: Long, targetMs: Long) {
        cancelExpiryTaskLocked()
        val exec = expiryExecutor ?: Executors.newSingleThreadScheduledExecutor(ThreadFactory { r ->
            Thread(r, "AgyWakeLeaseExpiry").apply { isDaemon = true }
        }).also { expiryExecutor = it }
        try {
            val gen = ++expiryScheduleSeq
            pendingExpiryTask = exec.schedule({
                synchronized(this@WakeLockHolder) {
                    if (expiryScheduleSeq == gen) {
                        pendingExpiryTask = null
                        scheduledExpiryTargetMs = Long.MIN_VALUE
                    }
                }
                pruneExpired()
            }, delayMs, TimeUnit.MILLISECONDS)
            scheduledExpiryTargetMs = targetMs
            scheduleCount++
        } catch (_: Throwable) {
            scheduledExpiryTargetMs = Long.MIN_VALUE
        }
    }

    @Synchronized
    internal fun getScheduleCount(): Int = scheduleCount

    private fun cancelExpiryTaskLocked() {
        expiryScheduleSeq++
        scheduledExpiryTargetMs = Long.MIN_VALUE
        val task = pendingExpiryTask
        if (task != null) {
            try {
                task.cancel(false)
            } catch (_: Throwable) {
            }
            pendingExpiryTask = null
        }
    }

    private fun notifyStreamingIdle() {
        val listener = streamingIdleListener
        if (listener != null) {
            try {
                listener.onStreamingBecameIdle()
            } catch (_: Throwable) {
            }
        }
    }

    private class AndroidLockBackend(private val appContext: Context) : LockBackend {
        private var wakeLock: PowerManager.WakeLock? = null
        private var wifiLock: WifiManager.WifiLock? = null

        private fun ensureLocks() {
            if (wakeLock == null) {
                try {
                    val pm = appContext.getSystemService(Context.POWER_SERVICE) as? PowerManager
                    if (pm != null) {
                        wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "agy::core").apply {
                            setReferenceCounted(false)
                        }
                    }
                } catch (e: Throwable) {
                    logWarn("wakelock creation failed: ${e.message}")
                }
            }
            if (wifiLock == null) {
                try {
                    val wm = appContext.getSystemService(Context.WIFI_SERVICE) as? WifiManager
                    if (wm != null) {
                        // FULL_HIGH_PERF keeps the radio awake during active background work
                        // (deprecated on 34+ but still honored for targetSdk 28).
                        @Suppress("DEPRECATION")
                        val wifiMode = WifiManager.WIFI_MODE_FULL_HIGH_PERF
                        wifiLock = wm.createWifiLock(wifiMode, "agy::core-wifi").apply {
                            setReferenceCounted(false)
                        }
                    }
                } catch (e: Throwable) {
                    logWarn("wifilock creation failed: ${e.message}")
                }
            }
        }

        override fun acquire(timeoutMs: Long) {
            ensureLocks()
            val boundedMs = maxOf(MIN_LEASE_TIMEOUT_MS, minOf(timeoutMs, MAX_LEASE_TIMEOUT_MS))
            val wl = wakeLock
            if (wl != null) {
                try {
                    // Always pass a finite timeout so the kernel guarantees release on leak.
                    wl.acquire(boundedMs)
                } catch (e: Throwable) {
                    logWarn("wakelock acquire failed: ${e.message}")
                }
            }
            val wifi = wifiLock
            if (wifi != null) {
                try {
                    if (!wifi.isHeld) {
                        wifi.acquire()
                    }
                } catch (e: Throwable) {
                    logWarn("wifilock acquire failed: ${e.message}")
                }
            }
        }

        override fun release() {
            val wl = wakeLock
            if (wl != null) {
                try {
                    if (wl.isHeld) {
                        wl.release()
                    }
                } catch (e: Throwable) {
                    logWarn("wakelock release failed: ${e.message}")
                }
            }
            val wifi = wifiLock
            if (wifi != null) {
                try {
                    if (wifi.isHeld) {
                        wifi.release()
                    }
                } catch (e: Throwable) {
                    logWarn("wifilock release failed: ${e.message}")
                }
            }
        }

        override fun isHeld(): Boolean {
            val wl = wakeLock
            val wifi = wifiLock
            if (wl == null && wifi == null) return false
            val cpuHeld = try {
                wl != null && wl.isHeld
            } catch (_: Throwable) {
                false
            }
            val wifiHeld = try {
                wifi != null && wifi.isHeld
            } catch (_: Throwable) {
                false
            }
            return (wl == null || cpuHeld) && (wifi == null || wifiHeld)
        }

        private fun logWarn(msg: String) {
            try {
                Log.w(TAG, msg)
            } catch (_: Throwable) {
            }
        }
    }

    companion object {
        private const val TAG = "WakeLockHolder"

        const val LEASE_CORE_STARTUP = "core-startup"
        const val LEASE_FOREGROUND = "foreground"
        const val LEASE_AI_STREAM = "ai-stream"
        const val LEASE_TUNNEL_ACTIVITY = "tunnel-activity"
        const val LEASE_GATEWAY_REQUEST = "gateway-request"
        const val LEASE_DAEMON_TASK = "daemon-task"
        const val LEASE_VOICE = "voice"
        const val LEASE_VOICE_STT = "voice-stt"
        const val LEASE_VOICE_TTS = "voice-tts"
        const val LEASE_VOICE_TRANSCRIBE = "voice-transcribe"
        const val LEASE_REMOTE_DESKTOP = "remote-desktop"
        const val LEASE_SIDECAR_SSE = "sidecar-sse"

        const val MIN_LEASE_TIMEOUT_MS = 1_000L
        const val DEFAULT_LEASE_TIMEOUT_MS = 10L * 60L * 1000L
        const val MAX_LEASE_TIMEOUT_MS = 30L * 60L * 1000L
        const val STARTUP_LEASE_TIMEOUT_MS = 90_000L
        const val FOREGROUND_LEASE_TIMEOUT_MS = 15L * 60L * 1000L
        const val STREAM_LEASE_TIMEOUT_MS = 10L * 60L * 1000L
        const val TUNNEL_ACTIVITY_LEASE_TIMEOUT_MS = 90_000L
        const val GATEWAY_REQUEST_LEASE_TIMEOUT_MS = 60_000L
        const val VOICE_LEASE_TIMEOUT_MS = 5L * 60L * 1000L
        const val REMOTE_DESKTOP_LEASE_TIMEOUT_MS = 15L * 60L * 1000L

        private const val EXPIRY_SWEEP_SLACK_MS = 50L

        /**
         * Returns monotonic milliseconds via [SystemClock.elapsedRealtime], falling back
         * to [System.nanoTime] for pure-JVM unit tests against `android.jar` stubs.
         */
        @JvmStatic
        fun monotonicNowMs(): Long {
            return try {
                SystemClock.elapsedRealtime()
            } catch (_: Throwable) {
                System.nanoTime() / 1_000_000L
            }
        }

        private val SYSTEM_CLOCK = object : Clock {
            override fun nowMs(): Long = monotonicNowMs()
        }

        @JvmStatic
        internal fun normalizeTag(tag: String?): String {
            if (tag == null) return "default"
            val trimmed = tag.trim()
            return if (trimmed.isEmpty()) "default" else trimmed
        }

        @JvmStatic
        fun clampTimeout(timeoutMs: Long): Long {
            if (timeoutMs <= 0L) return DEFAULT_LEASE_TIMEOUT_MS
            if (timeoutMs < MIN_LEASE_TIMEOUT_MS) return MIN_LEASE_TIMEOUT_MS
            if (timeoutMs > MAX_LEASE_TIMEOUT_MS) return MAX_LEASE_TIMEOUT_MS
            return timeoutMs
        }
    }
}
