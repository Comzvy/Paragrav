package com.paragrav.ui.startup

/**
 * Read-only view of first-launch preparation. Implementations observe files
 * and published core state; they do not drive install or retry.
 */
interface StartupProgress {

    enum class Phase {
        IDLE,
        DOWNLOADING_CORE,
        EXTRACTING_RUNTIME,
        EXTRACTING_WEB,
        STARTING_CORE,
        LOADING_UI,
        RESTARTING,
        READY,
        FAILED,
    }

    data class Snapshot(
        val phase: Phase,
        val advancing: Boolean,
        val filesWritten: Int,
        val bytesWritten: Long,
        val percent: Int,
        val fingerprint: String,
        val technicalDetail: String?,
    )

    fun snapshot(): Snapshot
}
