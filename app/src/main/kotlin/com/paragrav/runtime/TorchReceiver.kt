package com.paragrav.runtime

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.hardware.camera2.CameraCharacteristics
import android.hardware.camera2.CameraManager
import android.os.Build
import android.util.Log

/**
 * Handles flashlight (torch) control requests via broadcast `com.paragrav.ACTION_TORCH`.
 * Allows chat agent / shell scripts to control the torch directly and reliably.
 */
open class TorchReceiver : BroadcastReceiver() {

    override fun onReceive(context: Context?, intent: Intent?) {
        if (intent == null || ACTION_TORCH != intent.action) {
            return
        }
        var enable = intent.getBooleanExtra("enabled", true)
        if (intent.hasExtra("state")) {
            val state = intent.getStringExtra("state")
            if ("off".equals(state, ignoreCase = true) || "0" == state || "false".equals(state, ignoreCase = true)) {
                enable = false
            } else if ("on".equals(state, ignoreCase = true) || "1" == state || "true".equals(state, ignoreCase = true)) {
                enable = true
            }
        }
        setTorchMode(context, enable)
    }

    companion object {
        private const val TAG = "TorchReceiver"
        private const val ACTION_TORCH = "com.paragrav.ACTION_TORCH"

        @JvmStatic
        fun setTorchMode(context: Context?, enabled: Boolean) {
            if (context == null) return
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                try {
                    val camManager = context.getSystemService(Context.CAMERA_SERVICE) as? CameraManager
                    if (camManager != null) {
                        for (id in camManager.cameraIdList) {
                            try {
                                val chars = camManager.getCameraCharacteristics(id)
                                val flashAvailable = chars.get(CameraCharacteristics.FLASH_INFO_AVAILABLE)
                                val facing = chars.get(CameraCharacteristics.LENS_FACING)
                                if (flashAvailable == true) {
                                    camManager.setTorchMode(id, enabled)
                                    Log.i(TAG, "setTorchMode($id, $enabled) succeeded (facing=$facing)")
                                    break
                                }
                            } catch (t: Throwable) {
                                Log.d(TAG, "Camera $id check/set failed: ${t.message}")
                            }
                        }
                    }
                } catch (e: Throwable) {
                    Log.w(TAG, "failed to toggle torch: ${e.message}")
                }
            }
        }
    }
}
