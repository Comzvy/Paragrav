package com.paragrav.theme

import android.app.Activity
import android.content.Context
import android.content.res.Configuration
import com.paragrav.ui.MainActivity
import com.paragrav.util.MainThreadPost
import java.lang.ref.WeakReference

/** Owns the persisted theme mode and resolved current context. */
class ThemeController(context: Context) {

    private val appContext: Context = context.applicationContext ?: context
    @Volatile
    private var currentContextRef: WeakReference<Context>? = WeakReference(context)
    @Volatile
    private var mode: Int = ThemePrefs.load(appContext)

    private fun currentContext(): Context? = currentContextRef?.get()

    fun updateContext(context: Context?) {
        if (context != null) {
            currentContextRef = WeakReference(context)
        }
    }

    fun mode(): Int = mode

    fun setMode(newMode: Int) {
        if (newMode < ThemeColors.MODE_SYSTEM || newMode > ThemeColors.MODE_LIGHT) {
            return
        }
        mode = newMode
        ThemePrefs.save(appContext, newMode)
    }

    /**
     * Persist and apply an explicit "system"/"light"/"dark" choice (from the Web UI).
     * Returns false for any other value. Also keeps the launcher in sync.
     */
    fun setTheme(theme: String?): Boolean {
        when {
            ThemeColors.THEME_LIGHT.equals(theme, ignoreCase = true) -> setMode(ThemeColors.MODE_LIGHT)
            ThemeColors.THEME_DARK.equals(theme, ignoreCase = true) -> setMode(ThemeColors.MODE_DARK)
            "system".equals(theme, ignoreCase = true) || "default".equals(theme, ignoreCase = true) ->
                setMode(ThemeColors.MODE_SYSTEM)
            else -> return false
        }
        // The bridge calls this on a WebView thread; window/bars must change on
        // the main thread. Apply right away so status/nav bars and the window
        // background track the Web UI without waiting for a resume.
        val dark = isDark()
        val launcherVariant = resolveLauncherVariant()
        LauncherIconSwitcher.scheduleSwitch(launcherVariant)
        if (!MainActivity.isForegroundActive() && MainActivity.canSyncLauncherIconInBackground(appContext)) {
            LauncherIconSwitcher.applyPendingOrSync(appContext, launcherVariant)
        }
        val activity = currentContext() as? Activity
        if (activity != null && !activity.isFinishing && !activity.isDestroyed) {
            MainThreadPost.post {
                if (!activity.isFinishing && !activity.isDestroyed) {
                    if (activity is MainActivity) {
                        activity.applyNativeThemeColorsOnUiThread()
                    } else {
                        val ambient = AmbientThemePrefs.load(appContext)
                        if (ambient.enabled) {
                            ActivityPainter.apply(activity, ambient.isDarkSurface, ambient.surfaceColor())
                        } else {
                            ActivityPainter.apply(activity, dark)
                        }
                    }
                }
            }
        }
        return true
    }

    /**
     * User explicitly selected a theme mode in Settings.
     * Updates theme and schedules the launcher icon update without abruptly closing the app.
     */
    fun setThemeByUser(theme: String?): Boolean {
        val changed = setTheme(theme)
        LauncherIconSwitcher.scheduleSwitch(resolveLauncherVariant())
        return changed
    }

    /**
     * Called when the Web UI paints a visual theme. The Web UI only reports the
     * *resolved* "light"/"dark", never its "system" setting, so the mode is
     * reconciled instead of overwritten: a visual equal to the OS theme means
     * the UI follows the system; a mismatch means the user pinned a theme.
     */
    fun onVisualThemeChanged(visual: String?) {
        if (!ThemeColors.THEME_DARK.equals(visual, ignoreCase = true) &&
            !ThemeColors.THEME_LIGHT.equals(visual, ignoreCase = true)
        ) {
            return
        }
        val dark = ThemeColors.THEME_DARK.equals(visual, ignoreCase = true)
        val ambient = AmbientThemePrefs.load(appContext)
        if (!ambient.enabled) {
            val systemDark = isSystemDark()
            val reconciled = reconcileVisualThemeMode(mode, isDark(), dark, systemDark)
            if (reconciled != mode) {
                setMode(reconciled)
            }
        }
        val launcherDark = if (ambient.enabled) ambient.isDarkSurface else dark
        val customAccent = if (ambient.enabled) ambient.color else ThemePrefs.loadAccent(appContext)
        val launcherVariant = LauncherIconSwitcher.resolveVariant(
            dark = launcherDark,
            ambientEnabled = !customAccent.isNullOrBlank(),
            ambientColorHex = customAccent,
        )
        LauncherIconSwitcher.scheduleSwitch(launcherVariant)
        if (!MainActivity.isForegroundActive() && MainActivity.canSyncLauncherIconInBackground(appContext)) {
            LauncherIconSwitcher.applyPendingOrSync(appContext, launcherVariant)
        }
        val activity = currentContext() as? Activity
        if (activity != null && !activity.isFinishing && !activity.isDestroyed) {
            MainThreadPost.post {
                if (!activity.isFinishing && !activity.isDestroyed) {
                    if (activity is MainActivity) {
                        activity.applyNativeThemeColorsOnUiThread()
                    } else if (ambient.enabled) {
                        ActivityPainter.apply(activity, ambient.isDarkSurface, ambient.surfaceColor())
                    } else {
                        ActivityPainter.apply(activity, dark)
                    }
                }
            }
        }
    }

    /** Raw OS dark-mode state (ignores the persisted in-app mode). */
    fun isSystemDark(): Boolean = ThemeResolver.isSystemDark(currentContext() ?: appContext)

    /** Raw OS theme as a "light"/"dark" string. */
    fun getSystemTheme(): String = if (isSystemDark()) ThemeColors.THEME_DARK else ThemeColors.THEME_LIGHT

    /** Effective theme as a "light"/"dark" string (system mode is resolved). */
    fun getTheme(): String = if (isDark()) ThemeColors.THEME_DARK else ThemeColors.THEME_LIGHT

    fun isDark(): Boolean = isDark(currentContext() ?: appContext)

    fun isDark(context: Context?): Boolean =
        ThemeResolver.isDark(mode, context ?: currentContext() ?: appContext)

    fun getBackgroundColor(): Int = if (isDark()) ThemeColors.COLOR_DARK else ThemeColors.COLOR_LIGHT

    fun getBackgroundHex(): String = if (isDark()) ThemeColors.BG_DARK_HEX else ThemeColors.BG_LIGHT_HEX

    fun getForegroundHex(): String = if (isDark()) ThemeColors.FG_DARK_HEX else ThemeColors.FG_LIGHT_HEX

    fun isLauncherDark(): Boolean = isLauncherDark(null)

    fun isLauncherDark(config: Configuration?): Boolean {
        val ambient = AmbientThemePrefs.load(appContext)
        return resolveLauncherDark(
            mode = mode,
            systemDark = ThemeResolver.isSystemDark(config, currentContext() ?: appContext),
            ambientEnabled = ambient.enabled,
            ambientDark = ambient.isDarkSurface,
        )
    }

    fun resolveLauncherVariant(config: Configuration? = null): LauncherIconVariant {
        val ambient = AmbientThemePrefs.load(appContext)
        val dark = resolveLauncherDark(
            mode = mode,
            systemDark = ThemeResolver.isSystemDark(config, currentContext() ?: appContext),
            ambientEnabled = ambient.enabled,
            ambientDark = ambient.isDarkSurface,
        )
        val customAccent = if (ambient.enabled) ambient.color else ThemePrefs.loadAccent(appContext)
        return LauncherIconSwitcher.resolveVariant(
            dark = dark,
            ambientEnabled = !customAccent.isNullOrBlank(),
            ambientColorHex = customAccent,
        )
    }

    fun applyLauncherIcon() {
        LauncherIconSwitcher.apply(currentContext() ?: appContext, resolveLauncherVariant())
    }

    companion object {
        /**
         * Single source of truth for launcher icon polarity: when Ambient Glass is
         * enabled it follows [ambientDark] (`true` for Night, `false` for Light);
         * otherwise explicit dark/light pins override OS mode, and `MODE_SYSTEM`
         * follows [systemDark].
         */
        @JvmStatic
        @JvmOverloads
        internal fun resolveLauncherDark(
            mode: Int,
            systemDark: Boolean,
            ambientEnabled: Boolean,
            ambientDark: Boolean = true,
        ): Boolean = if (ambientEnabled) {
            ambientDark
        } else {
            when (mode) {
                ThemeColors.MODE_DARK -> true
                ThemeColors.MODE_LIGHT -> false
                else -> systemDark
            }
        }

        /**
         * Resolves authoritative launcher icon polarity directly from persisted
         * [AmbientThemePrefs], [ThemePrefs], and live OS configuration ([config] preferred).
         */
        @JvmStatic
        @JvmOverloads
        fun resolveLauncherDark(context: Context?, config: Configuration? = null): Boolean {
            val ambient = AmbientThemePrefs.load(context)
            if (ambient.enabled) {
                return ambient.isDarkSurface
            }
            if (context == null) {
                return ThemeResolver.nightFromConfiguration(config) ?: false
            }
            val appCtx = context.applicationContext ?: context
            val persistedMode = ThemePrefs.load(appCtx)
            val systemDark = ThemeResolver.isSystemDark(config, context)
            return resolveLauncherDark(persistedMode, systemDark, ambientEnabled = false)
        }

        /**
         * Resolves the authoritative launcher icon variant (polarity + theme color
         * preset) directly from persisted [AmbientThemePrefs], [ThemePrefs], and
         * live OS configuration.
         */
        @JvmStatic
        @JvmOverloads
        fun resolveLauncherVariant(context: Context?, config: Configuration? = null): LauncherIconVariant {
            val ambient = AmbientThemePrefs.load(context)
            val dark = resolveLauncherDark(context, config)
            val customAccent = if (ambient.enabled) ambient.color else ThemePrefs.loadAccent(context)
            return LauncherIconSwitcher.resolveVariant(
                dark = dark,
                ambientEnabled = !customAccent.isNullOrBlank(),
                ambientColorHex = customAccent,
            )
        }

        /**
         * Reconciles persisted theme mode when the Web UI paints a visual theme.
         * When the current persisted mode already resolves to [visualDark] (e.g., an explicit
         * dark pin while the OS is also dark), preserves [currentMode] so `theme_sync` callbacks
         * never revert explicit user pins back to `MODE_SYSTEM`.
         */
        @JvmStatic
        internal fun reconcileVisualThemeMode(
            currentMode: Int,
            currentIsDark: Boolean,
            visualDark: Boolean,
            systemDark: Boolean,
        ): Int {
            if (currentIsDark == visualDark) {
                return currentMode
            }
            return if (visualDark == systemDark) {
                ThemeColors.MODE_SYSTEM
            } else if (visualDark) {
                ThemeColors.MODE_DARK
            } else {
                ThemeColors.MODE_LIGHT
            }
        }
    }
}
