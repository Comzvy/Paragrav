package com.paragrav.core

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.util.Log
import com.paragrav.ui.MainActivity

/**
 * Non-exported, translucent trampoline that receives agent notification taps,
 * attaches the per-process [AgentNotificationManager.EXTRA_AGENT_NOTIFICATION_AUTH_TOKEN],
 * and brings the active launcher activity (`LauncherDarkActivity` /
 * `LauncherLightActivity` / live [MainActivity]) to front without
 * spawning a duplicate [MainActivity] instance.
 *
 * Because `android:exported="false"` is enforced by Android OS, third-party
 * apps cannot invoke this trampoline directly, while legitimate notification
 * [android.app.PendingIntent]s continue to work even across process restarts.
 */
class AgentNotificationTrampolineActivity : Activity() {

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        try {
            val forward = buildForwardIntent(this, intent)
            if (forward != null) {
                startActivity(forward)
            }
        } catch (t: Throwable) {
            Log.w(TAG, "Failed forwarding agent notification tap: ${t.message}")
        } finally {
            finish()
            try {
                @Suppress("DEPRECATION")
                overridePendingTransition(0, 0)
            } catch (_: Throwable) {
            }
        }
    }

    companion object {
        private const val TAG = "AgentNotifTrampoline"

        internal const val FORWARD_FLAGS = Intent.FLAG_ACTIVITY_NEW_TASK or
            Intent.FLAG_ACTIVITY_SINGLE_TOP or
            Intent.FLAG_ACTIVITY_CLEAR_TOP or
            Intent.FLAG_ACTIVITY_REORDER_TO_FRONT

        @JvmStatic
        internal fun buildForwardIntent(context: Context?, incoming: Intent?): Intent? {
            if (context == null) return null
            val forward = resolveTargetLaunchIntent(context)
            forward.action = AgentNotificationManager.ACTION_OPEN_AGENT_NOTIFICATION
            forward.addFlags(FORWARD_FLAGS)

            val rawCascadeId = incoming?.getStringExtra(AgentNotificationManager.EXTRA_AGENT_CASCADE_ID)
            val rawTag = incoming?.getStringExtra(AgentNotificationManager.EXTRA_AGENT_NOTIFICATION_TAG)
            val safeCascadeId = AgentNotificationManager.sanitizeCascadeId(rawCascadeId)
            val safeTag = AgentNotificationManager.sanitizeTag(rawTag, safeCascadeId)

            forward.putExtra(AgentNotificationManager.EXTRA_AGENT_NOTIFICATION_TAG, safeTag)
            if (safeCascadeId.isNotEmpty()) {
                forward.putExtra(AgentNotificationManager.EXTRA_AGENT_CASCADE_ID, safeCascadeId)
            }
            forward.putExtra(
                AgentNotificationManager.EXTRA_AGENT_NOTIFICATION_AUTH_TOKEN,
                AgentNotificationManager.getNotificationIntentToken()
            )
            return forward
        }

        @JvmStatic
        internal fun resolveTargetLaunchIntent(context: Context): Intent {
            val liveClass = MainActivity.getActiveLauncherClass()
            if (liveClass != null) {
                return Intent(context, liveClass)
            }
            try {
                val pm = context.packageManager
                if (pm != null) {
                    val launchIntent = pm.getLaunchIntentForPackage(context.packageName)
                    if (launchIntent != null) {
                        val comp = launchIntent.component
                        if (comp != null) {
                            return Intent().setComponent(comp)
                        }
                        return Intent(launchIntent)
                    }
                }
            } catch (t: Throwable) {
                Log.w(TAG, "getLaunchIntentForPackage failed: ${t.message}")
            }
            return Intent(context, MainActivity::class.java)
        }

        /** Pure-JVM target resolver helper for unit tests without Android stubs. */
        @JvmStatic
        internal fun resolveTargetActivityName(
            liveActivityClass: Class<*>?,
            launcherComponentClassName: String?
        ): String {
            if (liveActivityClass != null) {
                return liveActivityClass.name
            }
            if (launcherComponentClassName != null && launcherComponentClassName.trim().isNotEmpty()) {
                return launcherComponentClassName.trim()
            }
            return MainActivity::class.java.name
        }
    }
}
