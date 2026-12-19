package com.paragrav.ui.launcher

/**
 * Light-theme launcher entry. A real Activity trampoline (not an activity-alias)
 * so the OS starting window uses `SplashThemeLight` while [com.paragrav.ui.MainActivity]
 * remains the sole live task root. Only one launcher activity is enabled at a
 * time; see `LauncherIconSwitcher`.
 */
class LauncherLightActivity : LauncherTrampolineActivity()
