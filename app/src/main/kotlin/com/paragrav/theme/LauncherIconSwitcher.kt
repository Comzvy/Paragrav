package com.paragrav.theme

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import com.paragrav.ui.launcher.LauncherDarkActivity
import com.paragrav.ui.launcher.LauncherLightActivity

/**
 * Dynamic launcher icon switcher.
 *
 * Switches real launcher activities cleanly without killing the running app or
 * kicking the user out. Pending switches are applied when the app is backgrounded
 * (`onStop`) with `DONT_KILL_APP`.
 */
object LauncherIconSwitcher {

    private var pendingDark: Boolean? = null

    @JvmStatic
    @Synchronized
    fun scheduleSwitch(dark: Boolean) {
        pendingDark = dark
    }

    @JvmStatic
    @Synchronized
    fun apply(context: Context?, dark: Boolean) {
        if (context == null) return
        pendingDark = null
        try {
            val appContext = context.applicationContext ?: context
            val pm = appContext.packageManager
            val target = ComponentName(
                appContext,
                if (dark) LauncherDarkActivity::class.java else LauncherLightActivity::class.java,
            )
            val toDisable = ComponentName(
                appContext,
                if (dark) LauncherLightActivity::class.java else LauncherDarkActivity::class.java,
            )

            val targetEnabled = isComponentEffectivelyEnabled(pm, target, dark)
            val disableEnabled = isComponentEffectivelyEnabled(pm, toDisable, !dark)
            if (targetEnabled && !disableEnabled) return

            // 1. Enable target launcher activity
            pm.setComponentEnabledSetting(
                target,
                PackageManager.COMPONENT_ENABLED_STATE_ENABLED,
                PackageManager.DONT_KILL_APP,
            )
            // 2. Disable old launcher activity
            pm.setComponentEnabledSetting(
                toDisable,
                PackageManager.COMPONENT_ENABLED_STATE_DISABLED,
                PackageManager.DONT_KILL_APP,
            )
        } catch (_: Exception) {
        }
    }

    private fun isComponentEffectivelyEnabled(
        pm: PackageManager,
        component: ComponentName,
        defaultInManifest: Boolean,
    ): Boolean {
        return when (pm.getComponentEnabledSetting(component)) {
            PackageManager.COMPONENT_ENABLED_STATE_ENABLED -> true
            PackageManager.COMPONENT_ENABLED_STATE_DISABLED,
            PackageManager.COMPONENT_ENABLED_STATE_DISABLED_USER,
            PackageManager.COMPONENT_ENABLED_STATE_DISABLED_UNTIL_USED -> false
            else -> defaultInManifest
        }
    }

    /** Called when the app is backgrounded (`onStop`) to seamlessly apply launcher changes. */
    @JvmStatic
    @Synchronized
    fun onAppBackgrounded(context: Context?) {
        val targetDark = pendingDark
        if (targetDark != null && context != null) {
            apply(context, targetDark)
            pendingDark = null
        }
    }
}
