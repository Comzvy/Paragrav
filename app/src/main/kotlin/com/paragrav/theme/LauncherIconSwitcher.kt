package com.paragrav.theme

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import com.paragrav.ui.MainActivity
import com.paragrav.ui.launcher.LauncherAmberDarkActivity
import com.paragrav.ui.launcher.LauncherAmberLightActivity
import com.paragrav.ui.launcher.LauncherAuroraDarkActivity
import com.paragrav.ui.launcher.LauncherAuroraLightActivity
import com.paragrav.ui.launcher.LauncherCobaltDarkActivity
import com.paragrav.ui.launcher.LauncherCobaltLightActivity
import com.paragrav.ui.launcher.LauncherCrimsonDarkActivity
import com.paragrav.ui.launcher.LauncherCrimsonLightActivity
import com.paragrav.ui.launcher.LauncherDarkActivity
import com.paragrav.ui.launcher.LauncherIndigoDarkActivity
import com.paragrav.ui.launcher.LauncherIndigoLightActivity
import com.paragrav.ui.launcher.LauncherLightActivity
import com.paragrav.ui.launcher.LauncherOceanDarkActivity
import com.paragrav.ui.launcher.LauncherOceanLightActivity
import com.paragrav.ui.launcher.LauncherRoseDarkActivity
import com.paragrav.ui.launcher.LauncherRoseLightActivity
import com.paragrav.ui.launcher.LauncherTrampolineActivity

/**
 * Dynamic launcher icon variant binding theme polarity (Light/Dark) and accent
 * preset (Default Blue or any of the 7 Ambient Glass presets) to a concrete
 * `<activity>` trampoline in `AndroidManifest.xml`.
 */
enum class LauncherIconVariant(
    val presetId: String,
    val dark: Boolean,
    val activityClass: Class<*>,
    val defaultEnabledInManifest: Boolean = false,
) {
    DARK("default", true, LauncherDarkActivity::class.java, defaultEnabledInManifest = true),
    LIGHT("default", false, LauncherLightActivity::class.java),
    COBALT_DARK("cobalt", true, LauncherCobaltDarkActivity::class.java),
    COBALT_LIGHT("cobalt", false, LauncherCobaltLightActivity::class.java),
    INDIGO_DARK("indigo", true, LauncherIndigoDarkActivity::class.java),
    INDIGO_LIGHT("indigo", false, LauncherIndigoLightActivity::class.java),
    OCEAN_DARK("ocean", true, LauncherOceanDarkActivity::class.java),
    OCEAN_LIGHT("ocean", false, LauncherOceanLightActivity::class.java),
    AURORA_DARK("aurora", true, LauncherAuroraDarkActivity::class.java),
    AURORA_LIGHT("aurora", false, LauncherAuroraLightActivity::class.java),
    CRIMSON_DARK("crimson", true, LauncherCrimsonDarkActivity::class.java),
    CRIMSON_LIGHT("crimson", false, LauncherCrimsonLightActivity::class.java),
    ROSE_DARK("rose", true, LauncherRoseDarkActivity::class.java),
    ROSE_LIGHT("rose", false, LauncherRoseLightActivity::class.java),
    AMBER_DARK("amber", true, LauncherAmberDarkActivity::class.java),
    AMBER_LIGHT("amber", false, LauncherAmberLightActivity::class.java),
}

/**
 * Dynamic launcher icon switcher.
 *
 * Switches the lightweight launcher trampoline activities ([LauncherIconVariant])
 * without killing the running app or kicking the user out. Because [MainActivity]
 * (never disabled) is the sole live task root, switching launcher components on
 * `onStop()` or background configuration changes succeeds cleanly with
 * `DONT_KILL_APP`. As defense-in-depth, any switch that would disable a
 * currently live launcher component (including during a trampoline's brief
 * `onCreate` handoff) is still deferred until it exits.
 */
object LauncherIconSwitcher {

    private data class AmbientPresetColor(
        val id: String,
        val r: Int,
        val g: Int,
        val b: Int,
        val darkVariant: LauncherIconVariant,
        val lightVariant: LauncherIconVariant,
    )

    private val AMBIENT_PRESETS = listOf(
        AmbientPresetColor("cobalt", 0x26, 0x4A, 0xD9, LauncherIconVariant.COBALT_DARK, LauncherIconVariant.COBALT_LIGHT),
        AmbientPresetColor("indigo", 0x5B, 0x3C, 0xE6, LauncherIconVariant.INDIGO_DARK, LauncherIconVariant.INDIGO_LIGHT),
        AmbientPresetColor("ocean", 0x0D, 0x74, 0xB8, LauncherIconVariant.OCEAN_DARK, LauncherIconVariant.OCEAN_LIGHT),
        AmbientPresetColor("aurora", 0x0F, 0x8A, 0x78, LauncherIconVariant.AURORA_DARK, LauncherIconVariant.AURORA_LIGHT),
        AmbientPresetColor("crimson", 0xB8, 0x25, 0x4A, LauncherIconVariant.CRIMSON_DARK, LauncherIconVariant.CRIMSON_LIGHT),
        AmbientPresetColor("rose", 0xA6, 0x2B, 0x7A, LauncherIconVariant.ROSE_DARK, LauncherIconVariant.ROSE_LIGHT),
        AmbientPresetColor("amber", 0xC2, 0x6A, 0x18, LauncherIconVariant.AMBER_DARK, LauncherIconVariant.AMBER_LIGHT),
    )

    private var pendingVariant: LauncherIconVariant? = null

    /**
     * Resolves the matching [LauncherIconVariant] for the active theme state.
     * When [ambientEnabled] is false, returns the default Blue Light/Dark icon.
     * When [ambientEnabled] is true, matches [ambientColorHex] to the nearest
     * Ambient Glass preset (exact match for built-in presets).
     */
    @JvmStatic
    fun resolveVariant(
        dark: Boolean,
        ambientEnabled: Boolean,
        ambientColorHex: String?,
    ): LauncherIconVariant {
        if (!ambientEnabled) {
            return if (dark) LauncherIconVariant.DARK else LauncherIconVariant.LIGHT
        }
        val norm = AmbientThemePrefs.normalizeHex(ambientColorHex)
        val r = norm.substring(1, 3).toInt(16)
        val g = norm.substring(3, 5).toInt(16)
        val b = norm.substring(5, 7).toInt(16)
        var best = AMBIENT_PRESETS[0]
        var bestDist = Int.MAX_VALUE
        for (preset in AMBIENT_PRESETS) {
            val dr = r - preset.r
            val dg = g - preset.g
            val db = b - preset.b
            val dist = dr * dr + dg * dg + db * db
            if (dist < bestDist) {
                bestDist = dist
                best = preset
                if (dist == 0) break
            }
        }
        return if (dark) best.darkVariant else best.lightVariant
    }

    @JvmStatic
    @Synchronized
    fun scheduleSwitch(dark: Boolean) {
        pendingVariant = if (dark) LauncherIconVariant.DARK else LauncherIconVariant.LIGHT
    }

    @JvmStatic
    @Synchronized
    fun scheduleSwitch(variant: LauncherIconVariant) {
        pendingVariant = variant
    }

    @JvmStatic
    @Synchronized
    internal fun getPendingDark(): Boolean? = pendingVariant?.dark

    @JvmStatic
    @Synchronized
    internal fun getPendingVariant(): LauncherIconVariant? = pendingVariant

    @JvmStatic
    @Synchronized
    internal fun resetForTest() {
        pendingVariant = null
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
    ): Boolean = canSafelyApplySwitch(
        targetVariant = if (targetDark) LauncherIconVariant.DARK else LauncherIconVariant.LIGHT,
        liveActivityClassName = liveActivityClassName,
    )

    @JvmStatic
    internal fun canSafelyApplySwitch(
        targetVariant: LauncherIconVariant,
        liveActivityClassName: String?,
    ): Boolean {
        if (liveActivityClassName.isNullOrBlank()) {
            return true
        }
        if (liveActivityClassName == targetVariant.activityClass.name) {
            return true
        }
        // Only unsafe if the live activity is one of the launcher trampolines being disabled.
        return LauncherIconVariant.values().none { it.activityClass.name == liveActivityClassName }
    }

    @JvmStatic
    @Synchronized
    fun apply(context: Context?, dark: Boolean) {
        apply(context, if (dark) LauncherIconVariant.DARK else LauncherIconVariant.LIGHT)
    }

    @JvmStatic
    @Synchronized
    fun apply(context: Context?, variant: LauncherIconVariant) {
        if (context == null) return
        val liveClassName = MainActivity.getActiveLauncherClass()?.name
        val activeTrampolineName = LauncherTrampolineActivity.getActiveTrampolineClass()?.name
        if (!canSafelyApplySwitch(variant, liveClassName) ||
            !canSafelyApplySwitch(variant, activeTrampolineName)
        ) {
            pendingVariant = variant
            return
        }
        pendingVariant = null
        try {
            val appContext = context.applicationContext ?: context
            val pm = appContext.packageManager
            val target = ComponentName(appContext, variant.activityClass)

            val targetEnabled = isComponentEffectivelyEnabled(
                pm,
                target,
                variant.defaultEnabledInManifest,
            )
            val othersToDisable = LauncherIconVariant.values().filter { candidate ->
                candidate != variant && isComponentEffectivelyEnabled(
                    pm,
                    ComponentName(appContext, candidate.activityClass),
                    candidate.defaultEnabledInManifest,
                )
            }
            if (targetEnabled && othersToDisable.isEmpty()) return

            // 1. Enable target launcher activity first so a launcher entry always exists.
            if (!targetEnabled) {
                pm.setComponentEnabledSetting(
                    target,
                    PackageManager.COMPONENT_ENABLED_STATE_ENABLED,
                    PackageManager.DONT_KILL_APP,
                )
            }
            // 2. Disable all other enabled launcher activities.
            for (other in othersToDisable) {
                pm.setComponentEnabledSetting(
                    ComponentName(appContext, other.activityClass),
                    PackageManager.COMPONENT_ENABLED_STATE_DISABLED,
                    PackageManager.DONT_KILL_APP,
                )
            }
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
     * Attempts to apply any pending launcher icon switch.
     */
    @JvmStatic
    @Synchronized
    fun onAppBackgrounded(context: Context?) {
        val target = pendingVariant
        if (target != null && context != null) {
            apply(context, target)
        }
    }

    /**
     * Reconciles the launcher icon directly to the authoritative [authoritativeDark]
     * state (default blue polarity).
     */
    @JvmStatic
    @Synchronized
    fun applyPendingOrSync(context: Context?, authoritativeDark: Boolean) {
        if (context == null) return
        val variant = if (authoritativeDark) LauncherIconVariant.DARK else LauncherIconVariant.LIGHT
        applyPendingOrSync(context, variant)
    }

    /**
     * Reconciles the launcher icon directly to the authoritative [authoritativeVariant]
     * state, superseding any stale queued switch.
     */
    @JvmStatic
    @Synchronized
    fun applyPendingOrSync(context: Context?, authoritativeVariant: LauncherIconVariant) {
        if (context == null) return
        pendingVariant = authoritativeVariant
        apply(context, authoritativeVariant)
    }
}
