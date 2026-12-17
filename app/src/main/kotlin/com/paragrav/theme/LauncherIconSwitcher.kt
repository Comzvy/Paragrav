package com.paragrav.theme

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import com.paragrav.ui.MainActivity
import com.paragrav.ui.launcher.LauncherDarkActivity
import com.paragrav.ui.launcher.LauncherLightActivity

/**
 * Dynamic launcher icon switcher.
 *
 * Switches real launcher activities cleanly without killing the running app or
 * kicking the user out. Because disabling a real `<activity>` component while an
 * instance of that component is still alive causes Android WindowManager to
 * unconditionally force-finish the Activity and remove its Task (even with
 * `DONT_KILL_APP` — e.g. during Pixel Recents screenshots, Screenshot Edit/Share,
 * or transient app backgrounding), any switch that would disable the currently
 * live non-finishing Activity is deferred until the Activity exits or its Task
 * is removed.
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
    internal fun getPendingDark(): Boolean? = pendingDark

    @JvmStatic
    @Synchronized
    internal fun resetForTest() {
        pendingDark = null
    }

    @JvmStatic
    internal fun componentClassFor(dark: Boolean): Class<*> =
        if (dark) LauncherDarkActivity::class.java else LauncherLightActivity::class.java

    @JvmStatic
    internal fun componentToDisableFor(dark: Boolean): Class<*> =
        if (dark) LauncherLightActivity::class.java else LauncherDarkActivity::class.java

    /**
     * Pure-JVM safety invariant: a switch to [targetDark] may execute immediately
     * only when the component that will be disabled is NOT the currently live,
     * non-finishing Activity.
     */
    @JvmStatic
    internal fun canSafelyApplySwitch(
        targetDark: Boolean,
        liveActivityClassName: String?,
    ): Boolean {
        if (liveActivityClassName.isNullOrBlank()) {
            return true
        }
        return liveActivityClassName != componentToDisableFor(targetDark).name
    }

    @JvmStatic
    @Synchronized
    fun apply(context: Context?, dark: Boolean) {
        if (context == null) return
        val liveClassName = MainActivity.getActiveLauncherClass()?.name
        if (!canSafelyApplySwitch(dark, liveClassName)) {
            // Retain pending switch so it runs cleanly once this Activity finishes
            // or its Task is removed (never force-finishing the live Task).
            pendingDark = dark
            return
        }
        pendingDark = null
        try {
            val appContext = context.applicationContext ?: context
            val pm = appContext.packageManager
            val target = ComponentName(appContext, componentClassFor(dark))
            val toDisable = ComponentName(appContext, componentToDisableFor(dark))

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

    /**
     * Attempts to apply any pending launcher icon switch. If applying would disable
     * the live non-finishing Activity component, [apply] defers and keeps `pendingDark`
     * queued until Activity exit / task removal.
     */
    @JvmStatic
    @Synchronized
    fun onAppBackgrounded(context: Context?) {
        val targetDark = pendingDark
        if (targetDark != null && context != null) {
            apply(context, targetDark)
        }
    }

    /**
     * Applies any queued launcher icon switch (or reconciles to [fallbackDark])
     * when no live Activity of the component to disable is running.
     */
    @JvmStatic
    @Synchronized
    fun applyPendingOrSync(context: Context?, fallbackDark: Boolean) {
        if (context == null) return
        val desiredDark = pendingDark ?: fallbackDark
        apply(context, desiredDark)
    }
}
