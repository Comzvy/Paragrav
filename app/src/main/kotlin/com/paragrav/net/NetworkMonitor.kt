package com.paragrav.net

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.os.Build
import android.util.Log

/**
 * Watches the system default network and notifies its listener on every
 * connectivity change. Degrades to a no-op (older device, missing permission,
 * SecurityException) instead of breaking core startup.
 */
class NetworkMonitor(context: Context, private val listener: Listener) {

    fun interface Listener {
        fun onNetworkChanged()
    }

    private val appContext: Context = context.applicationContext

    private var connectivityManager: ConnectivityManager? = null
    private var callback: ConnectivityManager.NetworkCallback? = null
    private var registered: Boolean = false

    /** Idempotent. Safe to call from any thread; never throws. */
    @Synchronized
    fun register() {
        if (registered) {
            return
        }
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.N) {
            Log.i(TAG, "default network callback needs API 24; DNS refresh disabled")
            return
        }
        try {
            val cm = appContext.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
            if (cm == null) {
                Log.w(TAG, "ConnectivityManager unavailable; DNS refresh disabled")
                return
            }
            val cb = object : ConnectivityManager.NetworkCallback() {
                override fun onAvailable(network: Network) {
                    notifyChanged()
                }

                override fun onLost(network: Network) {
                    notifyChanged()
                }

                override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
                    notifyChanged()
                }
            }
            cm.registerDefaultNetworkCallback(cb)
            this.connectivityManager = cm
            this.callback = cb
            this.registered = true
            Log.i(TAG, "registered default network callback")
        } catch (e: SecurityException) {
            Log.w(TAG, "ACCESS_NETWORK_STATE missing; DNS refresh disabled", e)
        } catch (e: Exception) {
            Log.w(TAG, "cannot register network callback; DNS refresh disabled", e)
        }
    }

    /** Idempotent teardown. Safe to call from any thread; never throws. */
    @Synchronized
    fun unregister() {
        val cm = connectivityManager
        val cb = callback
        if (!registered || cm == null || cb == null) {
            registered = false
            callback = null
            return
        }
        try {
            cm.unregisterNetworkCallback(cb)
        } catch (e: Exception) {
            Log.w(TAG, "cannot unregister network callback", e)
        } finally {
            registered = false
            connectivityManager = null
            callback = null
        }
    }

    private fun notifyChanged() {
        try {
            listener.onNetworkChanged()
        } catch (e: Exception) {
            Log.w(TAG, "network change listener failed", e)
        }
    }

    companion object {
        private const val TAG = "NetworkMonitor"
    }
}
