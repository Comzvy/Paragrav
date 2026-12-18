package com.paragrav.core

import com.paragrav.runtime.RuntimeConfig
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CopyOnWriteArraySet
import java.util.concurrent.TimeUnit
import java.util.concurrent.locks.ReentrantLock
import kotlin.concurrent.withLock

/** Cross-component state shared by the service, the bridge and the UI. */
object CoreRuntimeState {

    fun interface StateListener {
        fun onCoreStateChanged()
    }

    enum class ReadyWaitOutcome {
        READY,
        ABORTED,
        TIMED_OUT,
    }

    private val readyLock = ReentrantLock()
    private val readyChanged = readyLock.newCondition()
    private val listeners = CopyOnWriteArraySet<StateListener>()
    private val firstPaintTasks = CopyOnWriteArrayList<Runnable>()

    /** Published once the core answers on its loopback port. */
    @Volatile
    @JvmField
    var serverUrl: String? = null

    @Volatile
    @JvmField
    var httpsPort: Int = RuntimeConfig.DEFAULT_HTTPS_PORT

    @Volatile
    @JvmField
    var csrfToken: String? = null

    @Volatile
    @JvmField
    var hubAuthSecret: String? = null

    /** Fail-closed startup error, surfaced to the UI instead of a hung splash. */
    @Volatile
    @JvmField
    var lastError: String? = null

    /** True while an unexpected exit is being auto-restarted (transient, not fatal). */
    @Volatile
    @JvmField
    var restarting: Boolean = false

    /** Bumped on every successful ready; the UI reloads the app when it changes. */
    @Volatile
    @JvmField
    var readyGeneration: Int = 0

    /**
     * Monotonically bumped immediately once the core's finalized loopback port +
     * web bundle are ready and the `language_server` child process has been spawned.
     */
    @Volatile
    @JvmField
    var launchGeneration: Int = 0

    /**
     * Currently active core launch generation (`> 0` only while a core spawned by
     * [markCoreLaunched] is starting or running; reset to `0` on stop, restart,
     * or error so stale generations never trigger premature preloads or hang waiters).
     */
    @Volatile
    @JvmField
    var activeLaunchGeneration: Int = 0

    /**
     * Launch generation whose parallel `/generated/main.js` preload stream failed,
     * timed out, or closed before completing the core-ready gate. Consumed by
     * `MainActivity` so the WebView reloads cleanly once `serverUrl` is ready.
     */
    @Volatile
    @JvmField
    var failedPreloadLaunchGeneration: Int = 0

    /** True once the activity has completed its first interactive UI paint in this session. */
    @Volatile
    @JvmField
    var firstUiPaintCompleted: Boolean = false

    @JvmStatic
    fun addStateListener(listener: StateListener?) {
        if (listener != null) {
            listeners.add(listener)
        }
    }

    @JvmStatic
    fun removeStateListener(listener: StateListener?) {
        if (listener != null) {
            listeners.remove(listener)
        }
    }

    @JvmStatic
    fun notifyStateChanged() {
        readyLock.withLock {
            readyChanged.signalAll()
        }
        for (listener in listeners) {
            try {
                listener.onCoreStateChanged()
            } catch (_: Throwable) {
            }
        }
    }

    /** Publishes finalized port and bumps [launchGeneration] / [activeLaunchGeneration] so WebView boot overlaps core boot. */
    @JvmStatic
    fun markCoreLaunched(port: Int) {
        readyLock.withLock {
            if (port in 1..65535) {
                httpsPort = port
            }
            serverUrl = null
            lastError = null
            launchGeneration++
            activeLaunchGeneration = launchGeneration
            failedPreloadLaunchGeneration = 0
            readyChanged.signalAll()
        }
        notifyListenersOnly()
    }

    /** Atomically publishes [serverUrl], bumps [readyGeneration], and wakes all waiters/listeners. */
    @JvmStatic
    fun markCoreReady(url: String) {
        readyLock.withLock {
            lastError = null
            restarting = false
            readyGeneration++
            serverUrl = url
            readyChanged.signalAll()
        }
        notifyListenersOnly()
    }

    /** Publishes a transient or fatal error and wakes all waiters/listeners immediately. */
    @JvmStatic
    fun markCoreError(error: String?, isRestarting: Boolean) {
        readyLock.withLock {
            restarting = isRestarting
            lastError = error
            activeLaunchGeneration = 0
            if (!isRestarting) {
                serverUrl = null
            }
            readyChanged.signalAll()
        }
        notifyListenersOnly()
    }

    /** Marks core as intentionally restarting and wakes waiters/listeners. */
    @JvmStatic
    fun markCoreRestarting() {
        readyLock.withLock {
            restarting = true
            serverUrl = null
            activeLaunchGeneration = 0
            readyChanged.signalAll()
        }
        notifyListenersOnly()
    }

    /** Clears active runtime state on service teardown and wakes any blocked waiters. */
    @JvmStatic
    fun markStopped() {
        readyLock.withLock {
            serverUrl = null
            lastError = null
            restarting = false
            activeLaunchGeneration = 0
            failedPreloadLaunchGeneration = 0
            readyChanged.signalAll()
        }
        notifyListenersOnly()
    }

    /**
     * Records that the parallel `/generated/main.js` preload stream for [launchGen]
     * aborted, timed out, or closed early, waking UI listeners to reload cleanly once ready.
     */
    @JvmStatic
    fun markPreloadFailed(launchGen: Int) {
        if (launchGen <= 0) return
        var changed = false
        readyLock.withLock {
            if (activeLaunchGeneration == launchGen && failedPreloadLaunchGeneration != launchGen) {
                failedPreloadLaunchGeneration = launchGen
                changed = true
                readyChanged.signalAll()
            }
        }
        if (changed) {
            notifyListenersOnly()
        }
    }

    /** Atomically checks and consumes a recorded preload failure for [launchGen]. */
    @JvmStatic
    fun consumePreloadFailed(launchGen: Int): Boolean {
        if (launchGen <= 0) return false
        readyLock.withLock {
            if (failedPreloadLaunchGeneration == launchGen) {
                failedPreloadLaunchGeneration = 0
                return true
            }
            return false
        }
    }

    /** Wakes threads blocked inside [awaitReadyForLaunchGeneration] (e.g. on stream close). */
    @JvmStatic
    fun wakeWaiters() {
        readyLock.withLock {
            readyChanged.signalAll()
        }
    }

    /**
     * Blocks the calling background/IO thread until the core reaches ready state
     * (`serverUrl != null && !restarting`) for [expectedLaunchGen], or aborts immediately
     * if [isCancelled] becomes true, a fatal error occurs, the service stops/restarts,
     * or a newer launch supersedes it.
     */
    @JvmStatic
    fun awaitReadyForLaunchGeneration(
        expectedLaunchGen: Int,
        timeoutMs: Long,
        isCancelled: () -> Boolean,
    ): ReadyWaitOutcome {
        if (isCancelled()) return ReadyWaitOutcome.ABORTED
        if (expectedLaunchGen > 0 && activeLaunchGeneration != expectedLaunchGen) {
            return ReadyWaitOutcome.ABORTED
        }
        if (serverUrl != null && !restarting &&
            (expectedLaunchGen <= 0 || activeLaunchGeneration == expectedLaunchGen)
        ) {
            return ReadyWaitOutcome.READY
        }
        val deadlineNs = System.nanoTime() + timeoutMs.coerceAtLeast(0L) * 1_000_000L
        readyLock.withLock {
            while (true) {
                if (isCancelled()) return ReadyWaitOutcome.ABORTED
                if (expectedLaunchGen > 0 && activeLaunchGeneration != expectedLaunchGen) {
                    return ReadyWaitOutcome.ABORTED
                }
                if (lastError != null && !restarting) {
                    return ReadyWaitOutcome.ABORTED
                }
                if (serverUrl != null && !restarting) {
                    return ReadyWaitOutcome.READY
                }
                val remainingNs = deadlineNs - System.nanoTime()
                if (remainingNs <= 0L) {
                    return ReadyWaitOutcome.TIMED_OUT
                }
                val waitNs = minOf(remainingNs, TimeUnit.MILLISECONDS.toNanos(250L))
                try {
                    readyChanged.awaitNanos(waitNs)
                } catch (_: InterruptedException) {
                    Thread.currentThread().interrupt()
                    return ReadyWaitOutcome.ABORTED
                }
            }
        }
    }

    /**
     * Registers a non-critical background task to run right after the first interactive
     * UI paint completes (avoiding startup CPU/I/O contention). Runs immediately if the
     * first paint has already happened.
     */
    @JvmStatic
    fun runAfterFirstPaint(task: Runnable) {
        val runNow = synchronized(firstPaintTasks) {
            if (firstUiPaintCompleted) {
                true
            } else {
                firstPaintTasks.add(task)
                false
            }
        }
        if (runNow) {
            try {
                task.run()
            } catch (_: Throwable) {
            }
        }
    }

    /** Signals that the UI has painted and dispatches any deferred post-startup work. */
    @JvmStatic
    fun markFirstUiPaintCompleted() {
        val snapshot: List<Runnable>
        synchronized(firstPaintTasks) {
            firstUiPaintCompleted = true
            if (firstPaintTasks.isEmpty()) {
                return
            }
            snapshot = ArrayList(firstPaintTasks)
            firstPaintTasks.clear()
        }
        for (task in snapshot) {
            try {
                task.run()
            } catch (_: Throwable) {
            }
        }
    }

    /** Resets first-paint tracking when a fresh service/process startup begins. */
    @JvmStatic
    fun resetFirstUiPaintForSession() {
        synchronized(firstPaintTasks) {
            firstUiPaintCompleted = false
            firstPaintTasks.clear()
        }
    }

    private fun notifyListenersOnly() {
        for (listener in listeners) {
            try {
                listener.onCoreStateChanged()
            } catch (_: Throwable) {
            }
        }
    }
}
