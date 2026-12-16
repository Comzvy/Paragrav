package com.paragrav.core

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import android.util.Log
import com.paragrav.ui.MainActivity

/**
 * Asks the user to exempt the app from battery optimization (Doze/App
 * Standby). Without the exemption Doze ignores the core's partial wake lock
 * and cuts network access once the screen is locked, which stalls the agent.
 * The prompt is rate-limited so a denial does not nag on every resume.
 */
object BatteryOptimization {

    private const val TAG = "BatteryOptimization"
    private const val PREFS = "agy_prefs"
    private const val KEY_LAST_PROMPT = "battery_opt_last_prompt_ms"
    private const val REPROMPT_INTERVAL_MS = 24L * 60L * 60L * 1000L

    @JvmStatic
    fun isIgnoring(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.M) {
            return true
        }
        return try {
            val pm = context.getSystemService(Context.POWER_SERVICE) as? PowerManager
            pm == null || pm.isIgnoringBatteryOptimizations(context.packageName)
        } catch (_: Exception) {
            true
        }
    }

    /** Shows the system exemption dialog at most once per day until granted. */
    @JvmStatic
    fun requestIfNeeded(activity: Activity?) {
        if (activity == null || isIgnoring(activity)) {
            return
        }
        val now = System.currentTimeMillis()
        val prefs = activity.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
        val last = prefs.getLong(KEY_LAST_PROMPT, 0L)
        if (now - last < REPROMPT_INTERVAL_MS) {
            return
        }
        prefs.edit().putLong(KEY_LAST_PROMPT, now).apply()
        try {
            MainActivity.suppressNextLauncherIconSwitch()
            val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS)
            intent.data = Uri.parse("package:${activity.packageName}")
            activity.startActivity(intent)
        } catch (e: Exception) {
            Log.w(TAG, "direct exemption dialog unavailable, opening settings list", e)
            try {
                MainActivity.suppressNextLauncherIconSwitch()
                activity.startActivity(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
            } catch (_: Exception) {
            }
        }
    }
}
