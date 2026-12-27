package com.paragrav.ui.storage

/**
 * Pure startup and Settings-return decisions for All files access.
 * The core itself lives in app-private storage and can start without this grant.
 */
object StorageAccessPolicy {

    enum class StartupAction {
        START_CORE,
        SHOW_EXPLANATION,
    }

    enum class ReturnAction {
        START_CORE,
        SHOW_REFUSAL,
        KEEP_WAITING,
    }

    @JvmStatic
    fun startupAction(granted: Boolean, postponed: Boolean): StartupAction {
        if (granted || postponed) {
            return StartupAction.START_CORE
        }
        return StartupAction.SHOW_EXPLANATION
    }

    @JvmStatic
    fun shouldOpenSettingsImmediately(): Boolean = false

    @JvmStatic
    fun onSettingsReturn(
        granted: Boolean,
        sawStopWhileAwaiting: Boolean,
        currentlyAwaiting: Boolean,
    ): ReturnAction {
        if (!currentlyAwaiting) {
            return ReturnAction.KEEP_WAITING
        }
        if (granted) {
            return ReturnAction.START_CORE
        }
        if (sawStopWhileAwaiting) {
            return ReturnAction.SHOW_REFUSAL
        }
        return ReturnAction.KEEP_WAITING
    }

    @JvmStatic
    fun onRuntimePermissionResult(granted: Boolean): ReturnAction =
        if (granted) ReturnAction.START_CORE else ReturnAction.SHOW_REFUSAL

    @JvmStatic
    fun persistPostponeOnLater(): Boolean = true

    @JvmStatic
    fun persistPostponeOnRefusalContinue(): Boolean = true
}
