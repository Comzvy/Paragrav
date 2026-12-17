package com.paragrav.core

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.graphics.drawable.Icon
import android.os.Build
import com.paragrav.BuildConfig
import com.paragrav.ui.MainActivity

/**
 * Builds, pins, and updates the persistent foreground service notification
 * with a direct Stop action and non-dismissible flags while active.
 */
object ForegroundNotification {

    const val NOTIFICATION_ID = 1001

    /**
     * New channel ID (migrated from legacy `core_channel`) using
     * [NotificationManager.IMPORTANCE_DEFAULT] with sound/vibration muted
     * so Android's "Hide silent notifications in status bar" does not suppress
     * the monochrome Paragrav status bar icon while the app is active.
     */
    const val CHANNEL_ID = "core_status_channel"
    internal const val LEGACY_CHANNEL_ID = "core_channel"
    internal const val CHANNEL_IMPORTANCE = NotificationManager.IMPORTANCE_DEFAULT

    /**
     * Intra-group sort key (`"zzzz_core_status"`) that keeps the persistent foreground service
     * card ordered beneath any Paragrav agent alert notifications when Android auto-groups
     * notifications, without affecting enqueue acceptance or status bar visibility.
     *
     * Note: Do NOT override `Notification.Builder.setWhen(...)` with a backdated/epoch timestamp
     * (such as `1L`). Android 16/17 `NotificationManagerService` enforces
     * `NOTIFICATION_MAX_AGE_AT_POST` (14 days) and silently drops stale `when` notifications
     * before enqueue (`Ignored enqueue for old <when> notification` / `numTooOld++`), removing
     * the notification from both the status bar and shade. Keeping the default current timestamp
     * with `setShowWhen(false)` matches Antigravity (`com.agy`) and keeps the status bar icon
     * visible while hiding the timestamp text.
     */
    internal const val LOW_RANK_SORT_KEY = "zzzz_core_status"
    internal const val DEFAULT_APP_NAME = "Paragrav"
    internal const val RUNNING_SUFFIX = "Running"
    private const val REQ_OPEN_APP = 1001
    private const val REQ_STOP_APP = 1002
    private const val REQ_REPOST = 1003

    /**
     * Resolved notification display fields for [build] and pure-JVM unit tests.
     *
     * - Default running state (`status` is null, blank, or matches [defaultRunningTitle]):
     *   `contentTitle = "<APP_NAME> Running"` (e.g. `"Paragrav Running"`), `contentText = null`
     *   so collapsed views display `"Paragrav Running"` directly and expanded views show the
     *   system app header (`Paragrav`), bold `"Paragrav Running"`, and the `Stop` action
     *   without duplicating `"Paragrav"` across consecutive lines.
     * - Explicit non-running/error status (e.g. `"Core stopped — open app to retry"`):
     *   `contentTitle = "<APP_NAME>"` (e.g. `"Paragrav"`), `contentText = status`
     *   so the notification does not falsely claim `"Paragrav Running"` while stopped or failed.
     */
    internal data class NotificationContent(
        @JvmField val contentTitle: String,
        @JvmField val contentText: String?,
        @JvmField val tickerText: String
    )

    @Volatile
    private var currentStatus: String? = null

    @Volatile
    private var cachedSmallIcon: Int = 0

    @Volatile
    private var cachedStopIcon: Int = -1

    @JvmStatic
    @JvmOverloads
    fun defaultRunningTitle(appName: String? = BuildConfig.APP_NAME): String {
        val cleanName = appName?.trim()?.takeIf { it.isNotEmpty() } ?: DEFAULT_APP_NAME
        return "$cleanName $RUNNING_SUFFIX"
    }

    @JvmStatic
    @JvmOverloads
    internal fun normalizeStatus(status: String?, appName: String? = BuildConfig.APP_NAME): String? {
        val trimmed = status?.trim()?.takeIf { it.isNotEmpty() } ?: return null
        return if (trimmed.equals(defaultRunningTitle(appName), ignoreCase = true)) null else trimmed
    }

    @JvmStatic
    @JvmOverloads
    internal fun resolveContent(
        status: String?,
        appName: String? = BuildConfig.APP_NAME
    ): NotificationContent {
        val cleanName = appName?.trim()?.takeIf { it.isNotEmpty() } ?: DEFAULT_APP_NAME
        val runningTitle = defaultRunningTitle(cleanName)
        val overrideStatus = normalizeStatus(status, cleanName)
        return if (overrideStatus == null) {
            NotificationContent(
                contentTitle = runningTitle,
                contentText = null,
                tickerText = runningTitle
            )
        } else {
            NotificationContent(
                contentTitle = cleanName,
                contentText = overrideStatus,
                tickerText = overrideStatus
            )
        }
    }

    @JvmStatic
    internal fun resolveCurrentContent(): NotificationContent = resolveContent(currentStatus)

    /**
     * Resolves the notification priority for [build] and pure-JVM regression tests.
     *
     * Always returns [Notification.PRIORITY_DEFAULT] (`0`) across all API levels (matching
     * Antigravity's `pri=0`) so neither pre-O SystemUI nor OEM/listener implementations ever
     * treat the foreground service notification as ambient or suppress its status bar icon
     * (as [Notification.PRIORITY_MIN] `-2` can). On API 26+, [CHANNEL_IMPORTANCE]
     * ([NotificationManager.IMPORTANCE_DEFAULT]) governs status bar visibility and `setPriority`
     * is only applied pre-O where it is non-deprecated.
     */
    @Suppress("DEPRECATION")
    @JvmStatic
    @JvmOverloads
    internal fun resolveNotificationPriority(sdkInt: Int = Build.VERSION.SDK_INT): Int =
        Notification.PRIORITY_DEFAULT

    @JvmStatic
    fun start(service: Service) {
        start(service, currentStatus)
    }

    @JvmStatic
    fun start(service: Service, status: String?) {
        currentStatus = normalizeStatus(status)
        val manager = service.getSystemService(Service.NOTIFICATION_SERVICE) as? NotificationManager
        ensureChannel(manager)
        val notification = build(service, currentStatus)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            service.startForeground(
                NOTIFICATION_ID,
                notification,
                ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC
            )
        } else {
            service.startForeground(NOTIFICATION_ID, notification)
        }
    }

    @JvmStatic
    fun update(service: Service, status: String?) {
        currentStatus = normalizeStatus(status)
        val manager = service.getSystemService(Service.NOTIFICATION_SERVICE) as? NotificationManager
        if (manager != null) {
            ensureChannel(manager)
            manager.notify(NOTIFICATION_ID, build(service, currentStatus))
        }
    }

    @JvmStatic
    private fun ensureChannel(manager: NotificationManager?) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && manager != null) {
            try {
                if (manager.getNotificationChannel(LEGACY_CHANNEL_ID) != null) {
                    manager.deleteNotificationChannel(LEGACY_CHANNEL_ID)
                }
            } catch (_: Exception) {
            }
            val channel = NotificationChannel(CHANNEL_ID, "Paragrav Core", CHANNEL_IMPORTANCE)
            channel.setSound(null, null)
            channel.enableVibration(false)
            channel.enableLights(false)
            channel.setShowBadge(false)
            channel.lockscreenVisibility = Notification.VISIBILITY_PUBLIC
            manager.createNotificationChannel(channel)
        }
    }

    @JvmStatic
    fun repostIfActive(service: Service) {
        start(service, currentStatus)
    }

    /**
     * Re-posts the foreground notification if it is not currently active in
     * [NotificationManager.getActiveNotifications] (e.g., after an Android 14+
     * user swipe when `deleteIntent` was rate-limited).
     */
    @JvmStatic
    fun ensureVisible(service: Service?) {
        if (service == null) return
        if (!isNotificationPosted(service)) {
            start(service, currentStatus)
        }
    }

    @JvmStatic
    internal fun isNotificationPosted(service: Service?): Boolean {
        if (service == null) return false
        try {
            val manager = service.getSystemService(Service.NOTIFICATION_SERVICE) as? NotificationManager
                ?: return false
            val active = manager.activeNotifications ?: return false
            for (sbn in active) {
                if (sbn != null && sbn.id == NOTIFICATION_ID && sbn.tag == null) {
                    return true
                }
            }
        } catch (_: Throwable) {
        }
        return false
    }

    @JvmStatic
    fun cancel(service: Service) {
        currentStatus = null
        try {
            service.stopForeground(Service.STOP_FOREGROUND_REMOVE)
        } catch (_: Exception) {
        }
        try {
            val manager = service.getSystemService(Service.NOTIFICATION_SERVICE) as? NotificationManager
            manager?.cancel(NOTIFICATION_ID)
        } catch (_: Exception) {
        }
    }

    private fun resolveSmallIcon(service: Service): Int {
        var icon = cachedSmallIcon
        if (icon != 0) return icon
        // Resolve monochrome Paragrav status bar VectorDrawable (ic_stat_antigravity ID kept
        // for resource compatibility) via getIdentifier so both release (com.paragrav) and dev
        // (com.paragrav.dev) builds as well as pure-JVM unit tests (compiled without R.java) work cleanly.
        val res = service.resources
        val pkg = service.packageName
        icon = res.getIdentifier("ic_stat_antigravity", "drawable", pkg)
        if (icon == 0) {
            icon = res.getIdentifier("ic_notification", "drawable", pkg)
        }
        if (icon == 0) {
            icon = android.R.drawable.stat_notify_sync
        } else {
            cachedSmallIcon = icon
        }
        return icon
    }

    private fun resolveStopIconRes(service: Service): Int {
        var resId = cachedStopIcon
        if (resId >= 0) return resId
        resId = service.resources.getIdentifier("ic_notification_stop", "drawable", service.packageName)
        cachedStopIcon = resId
        return resId
    }

    @Suppress("DEPRECATION")
    private fun build(service: Service, status: String?): Notification {
        val icon = resolveSmallIcon(service)

        var launchIntent = service.packageManager.getLaunchIntentForPackage(service.packageName)
        if (launchIntent == null) {
            launchIntent = Intent(service, MainActivity::class.java)
        }
        launchIntent.addFlags(
            Intent.FLAG_ACTIVITY_NEW_TASK
                or Intent.FLAG_ACTIVITY_SINGLE_TOP
                or Intent.FLAG_ACTIVITY_CLEAR_TOP
        )
        val contentPendingIntent = PendingIntent.getActivity(
            service,
            REQ_OPEN_APP,
            launchIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        val stopIntent = Intent(service, CoreServerService::class.java)
        stopIntent.action = CoreServerService.ACTION_STOP_APP
        val stopPendingIntent = PendingIntent.getService(
            service,
            REQ_STOP_APP,
            stopIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        val stopIconRes = resolveStopIconRes(service)
        val stopIcon = if (stopIconRes != 0) {
            Icon.createWithResource(service, stopIconRes)
        } else {
            Icon.createWithResource("android", android.R.drawable.ic_menu_close_clear_cancel)
        }
        val stopAction = Notification.Action.Builder(stopIcon, "Stop", stopPendingIntent).build()

        val repostIntent = Intent(service, CoreServerService::class.java)
        repostIntent.action = CoreServerService.ACTION_REPOST_NOTIFICATION
        val repostPendingIntent = PendingIntent.getService(
            service,
            REQ_REPOST,
            repostIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        val content = resolveContent(status)
        val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Notification.Builder(service, CHANNEL_ID)
        } else {
            Notification.Builder(service)
        }
        builder.setContentTitle(content.contentTitle)
            .setTicker(content.tickerText)
            .setSmallIcon(icon)
            .setContentIntent(contentPendingIntent)
            .setDeleteIntent(repostPendingIntent)
            .addAction(stopAction)
            .setOngoing(true)
            .setAutoCancel(false)
            .setOnlyAlertOnce(true)
            .setShowWhen(false)
            .setSortKey(LOW_RANK_SORT_KEY)
            .setLocalOnly(true)
            .setCategory(Notification.CATEGORY_SERVICE)
            .setVisibility(Notification.VISIBILITY_PUBLIC)

        if (!content.contentText.isNullOrBlank()) {
            builder.setContentText(content.contentText)
            builder.setStyle(Notification.BigTextStyle().bigText(content.contentText))
        }

        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            builder.setPriority(resolveNotificationPriority())
        }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            builder.setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE)
        }

        val notification = builder.build()
        notification.flags = notification.flags or Notification.FLAG_ONGOING_EVENT or Notification.FLAG_NO_CLEAR
        return notification
    }
}
