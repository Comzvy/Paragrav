package com.paragrav.gateway.handlers

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.os.Build
import android.util.Log
import org.json.JSONObject

/**
 * Handles native Android notifications (title, message, progress, channels, cancel).
 */
class NotificationHandler(context: Context) {

    private val context: Context = context.applicationContext ?: context
    private val manager: NotificationManager? =
        this.context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager
    @Volatile
    private var cachedSmallIcon: Int = 0

    init {
        initChannels()
    }

    private fun initChannels() {
        val mgr = manager ?: return
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val tasks = NotificationChannel(
                CHANNEL_TASKS,
                "Paragrav Tasks",
                NotificationManager.IMPORTANCE_DEFAULT,
            )
            tasks.description = "Notifications for ongoing AI agent and environment tasks"
            mgr.createNotificationChannel(tasks)

            val alerts = NotificationChannel(
                CHANNEL_ALERTS,
                "Paragrav Alerts",
                NotificationManager.IMPORTANCE_HIGH,
            )
            alerts.description = "High-priority alerts and task completions"
            mgr.createNotificationChannel(alerts)
        }
    }

    @Suppress("DEPRECATION")
    fun handle(payload: JSONObject): JSONObject {
        val resp = JSONObject()
        try {
            val action = if (payload.isNull("action")) "post" else payload.optString("action", "post")
            val rawTag = if (payload.isNull("tag")) "" else payload.optString("tag", "").trim()
            val tag = rawTag.ifEmpty { "agy_task" }
            val id = payload.optInt("id", (System.currentTimeMillis() % 100_000L).toInt())

            if ("cancel".equals(action, ignoreCase = true)) {
                manager?.cancel(tag, id)
                resp.put("ok", true)
                resp.put("cancelled", true)
                return resp
            }

            val title = if (payload.isNull("title")) "Paragrav" else payload.optString("title", "Paragrav")
            val message = if (payload.isNull("message")) "" else payload.optString("message", "")
            val progress = payload.optInt("progress", -1)
            val ongoing = payload.optBoolean("ongoing", false)
            val rawChannel = if (payload.isNull("channel")) CHANNEL_TASKS else payload.optString("channel", CHANNEL_TASKS).trim()
            val channel = if (rawChannel == CHANNEL_ALERTS) CHANNEL_ALERTS else CHANNEL_TASKS

            val mgr = manager
            if (mgr == null) {
                resp.put("ok", false)
                resp.put("error", "NotificationManager unavailable")
                return resp
            }

            var icon = cachedSmallIcon
            if (icon == 0) {
                icon = context.resources.getIdentifier(
                    "ic_stat_antigravity",
                    "drawable",
                    context.packageName,
                )
                if (icon == 0) {
                    icon = context.resources.getIdentifier(
                        "ic_notification",
                        "drawable",
                        context.packageName,
                    )
                }
                if (icon == 0) {
                    icon = android.R.drawable.ic_dialog_info
                }
                cachedSmallIcon = icon
            }

            val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                Notification.Builder(context, channel)
            } else {
                Notification.Builder(context)
            }

            builder.setContentTitle(title)
                .setContentText(message)
                .setSmallIcon(icon)
                .setOngoing(ongoing)
                .setAutoCancel(!ongoing)

            if (progress >= 0) {
                builder.setProgress(100, minOf(100, maxOf(0, progress)), false)
            } else if ("indeterminate".equals(payload.optString("progress_mode"), ignoreCase = true)) {
                builder.setProgress(0, 0, true)
            }

            mgr.notify(tag, id, builder.build())

            resp.put("ok", true)
            resp.put("tag", tag)
            resp.put("id", id)
        } catch (e: Exception) {
            Log.w(TAG, "Notification error: ${e.message}")
            try {
                resp.put("ok", false)
                resp.put("error", e.message)
            } catch (_: Exception) {
            }
        }
        return resp
    }

    companion object {
        private const val TAG = "NotificationHandler"
        const val CHANNEL_TASKS = "agy_tasks"
        const val CHANNEL_ALERTS = "agy_alerts"
    }
}
