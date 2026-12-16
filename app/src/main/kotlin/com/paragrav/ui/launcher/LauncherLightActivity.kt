package com.paragrav.ui.launcher

import com.paragrav.ui.MainActivity

/**
 * Light-theme launcher entry. A real Activity (not an activity-alias) so the OS
 * starting window uses `SplashThemeLight`; the alias theme is ignored by the
 * system splash. Only one launcher activity is enabled at a time; see
 * `LauncherIconSwitcher`.
 */
class LauncherLightActivity : MainActivity()
