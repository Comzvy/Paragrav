package com.paragrav.runtime

import android.content.Context
import com.paragrav.net.NetworkMonitor

/** Owns the single network monitor for the process. */
class NetworkMonitorHolder(context: Context) {

    private val appContext: Context = context.applicationContext
    private var monitor: NetworkMonitor? = null

    /** Registers the default-network callback once; refreshes DNS on changes. */
    @Synchronized
    fun start() {
        val m = monitor ?: NetworkMonitor(appContext, object : NetworkMonitor.Listener {
            override fun onNetworkChanged() {
                NetworkConfigWriter.write(appContext)
                EnvInstallScheduler.retryPendingSeedsAsync(appContext)
            }
        }).also { monitor = it }
        m.register()
    }

    /** Safe to call on teardown, repeatedly. */
    @Synchronized
    fun unregister() {
        monitor?.unregister()
    }
}
