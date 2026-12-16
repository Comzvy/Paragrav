package com.paragrav.core

import com.paragrav.runtime.RuntimeConfig

/** Cross-component state shared by the service, the bridge and the UI. */
object CoreRuntimeState {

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
}
