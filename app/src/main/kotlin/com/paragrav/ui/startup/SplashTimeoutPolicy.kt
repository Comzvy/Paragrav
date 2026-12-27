package com.paragrav.ui.startup

/**
 * Splash timeout that stays open while preparation is still advancing.
 * A stall with no progress still fails closed after [stallTimeoutMs].
 */
object SplashTimeoutPolicy {

    const val DEFAULT_STALL_TIMEOUT_MS = 60_000L
    const val PREPARING_AFTER_MS = 3_000L
    const val LONGER_THAN_USUAL_AFTER_MS = 15_000L

    data class State(
        val startedAtMs: Long,
        val lastAdvanceAtMs: Long,
        val lastFingerprint: String?,
    )

    @JvmStatic
    fun initial(nowMs: Long): State = State(nowMs, nowMs, null)

    @JvmStatic
    fun onProgress(state: State, nowMs: Long, snapshot: StartupProgress.Snapshot): State {
        val fingerprint = snapshot.fingerprint
        val advanced = snapshot.advancing ||
            (state.lastFingerprint != null && state.lastFingerprint != fingerprint) ||
            state.lastFingerprint == null
        return if (advanced) {
            State(state.startedAtMs, nowMs, fingerprint)
        } else {
            state.copy(lastFingerprint = fingerprint)
        }
    }

    @JvmStatic
    fun shouldShowFatal(
        state: State,
        nowMs: Long,
        snapshot: StartupProgress.Snapshot?,
        stallTimeoutMs: Long = DEFAULT_STALL_TIMEOUT_MS,
    ): Boolean {
        if (snapshot?.phase == StartupProgress.Phase.READY ||
            snapshot?.phase == StartupProgress.Phase.LOADING_UI
        ) {
            return false
        }
        if (snapshot?.advancing == true) {
            return false
        }
        return nowMs - state.lastAdvanceAtMs >= stallTimeoutMs
    }

    @JvmStatic
    fun showPreparingCopy(state: State, nowMs: Long): Boolean =
        nowMs - state.startedAtMs >= PREPARING_AFTER_MS

    @JvmStatic
    fun showLongerThanUsual(state: State, nowMs: Long): Boolean =
        nowMs - state.startedAtMs >= LONGER_THAN_USUAL_AFTER_MS
}
