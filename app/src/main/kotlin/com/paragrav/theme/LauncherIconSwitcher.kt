package com.paragrav.theme

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import com.paragrav.ui.MainActivity
import com.paragrav.ui.launcher.LauncherDarkActivity
import com.paragrav.ui.launcher.LauncherLightActivity
import com.paragrav.ui.launcher.LauncherTrampolineActivity

/**
 * Dynamic launcher icon switcher.
 *
 * Switches the lightweight launcher trampoline activities ([LauncherDarkActivity]
 * and [LauncherLightActivity]) without killing the running app or kicking the
 * user out. Because [MainActivity] (never disabled) is the sole live task root,
 * switching launcher components on `onStop()` or background configuration
 * changes succeeds cleanly with `DONT_KILL_APP`. As defense-in-depth, any switch
 * that would disable a currently live launcher component (including during a
 * trampoline's brief `onCreate` handoff) is still deferred until it exits.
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
        val activeTrampolineName = LauncherTrampolineActivity.getActiveTrampolineClass()?.name
        if (!canSafelyApplySwitch(dark, liveClassName) ||
            !canSafelyApplySwitch(dark, activeTrampolineName)
        ) {
            // Retain pending switch so it runs cleanly once this Activity finishes
            // or its Task is removed (never force-finishing a live launcher component).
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
     * Reconciles the launcher icon directly to the authoritative [authoritativeDark]
     * state, superseding any stale queued `pendingDark` (for example after OS
     * day/night mode changed while the app was backgrounded).
     */
    @JvmStatic
    @Synchronized
    fun applyPendingOrSync(context: Context?, authoritativeDark: Boolean) {
        if (context == null) return
        pendingDark = authoritativeDark
        apply(context, authoritativeDark)
    }
}
