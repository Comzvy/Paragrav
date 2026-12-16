package com.paragrav.theme

import android.app.UiModeManager
import android.content.Context
import android.content.res.Configuration

/** Resolves an explicit or system-following mode to darkness. */
object ThemeResolver {

    @JvmStatic
    fun isDark(mode: Int, context: Context?): Boolean = when (mode) {
        ThemeColors.MODE_DARK -> true
        ThemeColors.MODE_LIGHT -> false
        else -> isSystemDark(context)
    }

    /**
     * Raw OS dark-mode state, independent of the persisted in-app mode. The
     * Web UI's "system" theme is driven by this value.
     */
    @JvmStatic
    fun isSystemDark(context: Context?): Boolean {
        if (context == null) {
            return false
        }

        // 1. Try context Configuration (Activity reflects onConfigurationChanged immediately)
        nightFromConfig(context)?.let { return it }

        // 2. Try ApplicationContext Configuration
        try {
            val appCtx = context.applicationContext
            if (appCtx != null && appCtx !== context) {
                nightFromConfig(appCtx)?.let { return it }
            }
        } catch (_: Exception) {
        }

        // 3. Ask UiModeManager directly (explicit yes/no night modes only)
        try {
            val ui = context.getSystemService(Context.UI_MODE_SERVICE) as? UiModeManager
            if (ui != null) {
                val night = ui.nightMode
                if (night == UiModeManager.MODE_NIGHT_YES) {
                    return true
                }
                if (night == UiModeManager.MODE_NIGHT_NO) {
                    return false
                }
            }
        } catch (_: Exception) {
        }

        // Fallback: default light
        return false
    }

    private fun nightFromConfig(context: Context): Boolean? = try {
        val uiMode = context.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK
        when (uiMode) {
            Configuration.UI_MODE_NIGHT_YES -> true
            Configuration.UI_MODE_NIGHT_NO -> false
            else -> null
        }
    } catch (_: Exception) {
        null
    }
}
