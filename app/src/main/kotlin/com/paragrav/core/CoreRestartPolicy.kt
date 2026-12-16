package com.paragrav.core

/** Restart budget and exponential backoff for the core supervisor. */
object CoreRestartPolicy {

    /** Uptime that proves the core is stable and refills the restart budget. */
    const val SUSTAINED_READY_MS = 60000L
    const val MAX_RESTARTS = 3
    const val RESTART_BASE_MS = 1000L
    const val RESTART_MAX_MS = 30000L

    @JvmStatic
    fun delayFor(attempt: Int): Long {
        val shift = minOf(attempt - 1, 5)
        return minOf(RESTART_BASE_MS shl shift, RESTART_MAX_MS)
    }
}
