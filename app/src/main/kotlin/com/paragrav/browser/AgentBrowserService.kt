package com.paragrav.browser

import android.annotation.TargetApi
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.os.Binder
import android.os.Build
import android.os.IBinder
import android.os.Process
import android.util.Log
import com.paragrav.util.IoUtil
import java.io.File

/**
 * Isolated `:browser` process service that hosts Chromium WebView tabs and
 * exposes a CDP adapter over loopback for [AgentBrowserCdpRouter].
 * Bound lazily via `Context.BIND_AUTO_CREATE`.
 */
class AgentBrowserService : Service() {

    private val binder: IBinder = Binder()
    private val stateLock = Any()
    private var tabManager: AgentBrowserTabManager? = null
    private var cdpAdapter: AgentBrowserCdpAdapter? = null
    private var readyWaiter: Thread? = null

    @Volatile
    private var destroyed: Boolean = false

    override fun onCreate() {
        super.onCreate()
        destroyed = false
        BrowserProcessInit.ensureInit(this)

        val tm = AgentBrowserTabManager.getInstance(this)
        tabManager = tm
        tm.ensureAtLeastOneTab()

        val adapter = AgentBrowserCdpAdapter(tm)
        cdpAdapter = adapter
        val adapterPort = try {
            adapter.start()
        } catch (e: Exception) {
            Log.e(TAG, "Failed to start AgentBrowserCdpAdapter: ${e.message}", e)
            cdpAdapter = null
            tm.destroyAll()
            tabManager = null
            stopSelf()
            return
        }

        readyWaiter = Thread({ publishWhenLocalCdpReady(adapter, adapterPort) }, "AgyBrowserReadyWaiter").apply {
            isDaemon = true
            start()
        }

        postNotification()
    }

    private fun publishWhenLocalCdpReady(adapter: AgentBrowserCdpAdapter, adapterPort: Int) {
        val deadline = System.currentTimeMillis() + 5000L
        var ready = false
        while (!destroyed && System.currentTimeMillis() < deadline) {
            try {
                val body = adapter.getLocalClient().httpGetBody("/json/version")
                if (body.contains("Browser")) {
                    ready = true
                    break
                }
            } catch (_: Exception) {
            }
            try {
                Thread.sleep(50)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
                return
            }
        }
        if (!ready) {
            Log.w(TAG, "Timed out waiting for local @webview_devtools_remote readiness; skipping state publish")
            return
        }
        synchronized(stateLock) {
            if (destroyed) {
                return
            }
            val stateFile = getStateFile(filesDir)
            CdpConfigSeeder.writeSecretTextAtomic(
                stateFile,
                "${Process.myPid()}\n$adapterPort\n${adapter.getAdapterToken()}\n",
            )
        }
        Log.i(TAG, "AgentBrowser ready pid=${Process.myPid()} adapterPort=$adapterPort")
    }

    @Suppress("DEPRECATION")
    private fun postNotification() {
        try {
            val nm = getSystemService(NOTIFICATION_SERVICE) as? NotificationManager ?: return
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                Api26.ensureChannel(nm)
            }
            val openIntent = Intent(this, AgentBrowserActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            val flags = PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
            val pi = PendingIntent.getActivity(this, 0, openIntent, flags)

            val b = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                Api26.newBuilder(this)
            } else {
                Notification.Builder(this)
            }
            b.setContentTitle("Paragrav Browser")
                .setContentText("Paragrav Browser active \u2014 Tap to view")
                .setSmallIcon(android.R.drawable.ic_menu_view)
                .setContentIntent(pi)
                .setAutoCancel(true)
            nm.notify(NOTIFICATION_ID, b.build())
        } catch (_: Throwable) {
        }
    }

    private fun cancelNotification() {
        try {
            val nm = getSystemService(NOTIFICATION_SERVICE) as? NotificationManager
            nm?.cancel(NOTIFICATION_ID)
        } catch (_: Throwable) {
        }
    }

    override fun onBind(intent: Intent?): IBinder = binder

    override fun onDestroy() {
        destroyed = true
        val waiter = readyWaiter
        readyWaiter = null
        waiter?.interrupt()
        if (waiter != null && waiter !== Thread.currentThread()) {
            try {
                waiter.join(500L)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
            }
        }
        synchronized(stateLock) {
            IoUtil.deleteQuietly(getStateFile(filesDir))
        }
        cancelNotification()
        cdpAdapter?.stop()
        tabManager?.destroyAll()
        super.onDestroy()
    }

    @TargetApi(Build.VERSION_CODES.O)
    private object Api26 {
        fun ensureChannel(nm: NotificationManager) {
            val channel = NotificationChannel(
                CHANNEL_ID, "Paragrav Browser", NotificationManager.IMPORTANCE_LOW,
            ).apply {
                setShowBadge(false)
            }
            nm.createNotificationChannel(channel)
        }

        fun newBuilder(service: Service): Notification.Builder =
            Notification.Builder(service, CHANNEL_ID)
    }

    companion object {
        private const val TAG = "AgentBrowserService"
        private const val CHANNEL_ID = "agent_browser_channel"
        private const val NOTIFICATION_ID = 1002

        @JvmStatic
        fun getStateFile(filesDir: File): File = File(filesDir, "logs/agent_browser.state")
    }
}
