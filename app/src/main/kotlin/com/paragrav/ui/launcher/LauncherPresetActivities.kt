package com.paragrav.ui.launcher

/**
 * Theme-colored launcher trampoline activities for Ambient Glass presets.
 *
 * Each subclass is a lightweight real `<activity>` trampoline bound to a fixed
 * preset-colored adaptive icon and polarity-matched OS starting-window theme
 * (`SplashThemeDark` / `SplashThemeLight`), while [com.paragrav.ui.MainActivity]
 * remains the sole live task root. Only one launcher activity is enabled at a
 * time; see `LauncherIconSwitcher`.
 */
class LauncherCobaltDarkActivity : LauncherTrampolineActivity()
class LauncherCobaltLightActivity : LauncherTrampolineActivity()

class LauncherIndigoDarkActivity : LauncherTrampolineActivity()
class LauncherIndigoLightActivity : LauncherTrampolineActivity()

class LauncherOceanDarkActivity : LauncherTrampolineActivity()
class LauncherOceanLightActivity : LauncherTrampolineActivity()

class LauncherAuroraDarkActivity : LauncherTrampolineActivity()
class LauncherAuroraLightActivity : LauncherTrampolineActivity()

class LauncherCrimsonDarkActivity : LauncherTrampolineActivity()
class LauncherCrimsonLightActivity : LauncherTrampolineActivity()

class LauncherRoseDarkActivity : LauncherTrampolineActivity()
class LauncherRoseLightActivity : LauncherTrampolineActivity()

class LauncherAmberDarkActivity : LauncherTrampolineActivity()
class LauncherAmberLightActivity : LauncherTrampolineActivity()
