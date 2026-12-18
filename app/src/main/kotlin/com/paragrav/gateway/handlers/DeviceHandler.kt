package com.paragrav.gateway.handlers

import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.net.ConnectivityManager
import android.os.BatteryManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.VibrationEffect
import android.os.Vibrator
import android.widget.Toast
import org.json.JSONObject
import java.util.Locale

/**
 * Handles device-level telemetry, haptic feedback, and toast notifications.
 */
class DeviceHandler(context: Context) {

    private val context: Context = context.applicationContext ?: context
    private val mainHandler = Handler(Looper.getMainLooper())

    @Suppress("DEPRECATION")
    fun handleSystemInfo(): JSONObject {
        val resp = JSONObject()
        try {
            resp.put("ok", true)

            // Battery
            val batteryIntent = context.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
            if (batteryIntent != null) {
                val level = batteryIntent.getIntExtra(BatteryManager.EXTRA_LEVEL, -1)
                val scale = batteryIntent.getIntExtra(BatteryManager.EXTRA_SCALE, -1)
                val status = batteryIntent.getIntExtra(BatteryManager.EXTRA_STATUS, -1)
                val charging = status == BatteryManager.BATTERY_STATUS_CHARGING ||
                    status == BatteryManager.BATTERY_STATUS_FULL
                resp.put("battery", if (scale > 0) ((level / scale.toFloat()) * 100f).toInt() else level)
                resp.put("charging", charging)
            }

            // Network
            val cm = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
            if (cm != null) {
                val net = cm.activeNetworkInfo
                if (net != null && net.isConnected) {
                    resp.put("network", net.typeName?.lowercase(Locale.US) ?: "unknown")
                } else {
                    resp.put("network", "offline")
                }
            }

            // Storage
            val filesDir = context.filesDir
            resp.put("storage_free_mb", filesDir.usableSpace / (1024L * 1024L))

            // Memory
            val rt = Runtime.getRuntime()
            resp.put("memory_free_mb", (rt.maxMemory() - (rt.totalMemory() - rt.freeMemory())) / (1024L * 1024L))
        } catch (e: Exception) {
            try {
                resp.put("ok", false)
                resp.put("error", e.message)
            } catch (_: Exception) {
            }
        }
        return resp
    }

    @Suppress("DEPRECATION")
    fun handleVibrate(payload: JSONObject): JSONObject {
        val resp = JSONObject()
        try {
            val vibrator = context.getSystemService(Context.VIBRATOR_SERVICE) as? Vibrator
            if (vibrator != null && vibrator.hasVibrator()) {
                val duration = payload.optLong("duration_ms", 100L).coerceIn(1L, 5_000L)
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                    vibrator.vibrate(VibrationEffect.createOneShot(duration, VibrationEffect.DEFAULT_AMPLITUDE))
                } else {
                    vibrator.vibrate(duration)
                }
                resp.put("ok", true)
            } else {
                resp.put("ok", false)
                resp.put("error", "vibrator not available")
            }
        } catch (e: Exception) {
            try {
                resp.put("ok", false)
                resp.put("error", e.message)
            } catch (_: Exception) {
            }
        }
        return resp
    }

    fun handleToast(payload: JSONObject): JSONObject {
        val resp = JSONObject()
        try {
            val message = payload.optString("message", "")
            val isLong = "long".equals(payload.optString("duration"), ignoreCase = true)
            mainHandler.post {
                try {
                    Toast.makeText(context, message, if (isLong) Toast.LENGTH_LONG else Toast.LENGTH_SHORT).show()
                } catch (_: Throwable) {
                }
            }
            resp.put("ok", true)
        } catch (e: Exception) {
            try {
                resp.put("ok", false)
                resp.put("error", e.message)
            } catch (_: Exception) {
            }
        }
        return resp
    }
}
