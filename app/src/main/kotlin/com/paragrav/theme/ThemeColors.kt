package com.paragrav.theme

/** Resolved colors and mode names. Three modes collapse to two real themes. */
object ThemeColors {
    const val MODE_SYSTEM: Int = 0
    const val MODE_DARK: Int = 1
    const val MODE_LIGHT: Int = 2

    const val COLOR_DARK: Int = 0xFF101010.toInt()
    const val COLOR_LIGHT: Int = 0xFFFFFFFF.toInt()

    const val THEME_DARK: String = "dark"
    const val THEME_LIGHT: String = "light"

    const val BG_DARK_HEX: String = "#101010"
    const val BG_LIGHT_HEX: String = "#ffffff"
    const val FG_DARK_HEX: String = "#ffffff"
    const val FG_LIGHT_HEX: String = "#101010"
}
