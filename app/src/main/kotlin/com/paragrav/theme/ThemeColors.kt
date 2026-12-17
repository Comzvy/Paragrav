package com.paragrav.theme

/** Resolved colors and mode names. Three modes collapse to two real themes. */
object ThemeColors {
    const val MODE_SYSTEM: Int = 0
    const val MODE_DARK: Int = 1
    const val MODE_LIGHT: Int = 2

    const val COLOR_DARK: Int = 0xFF131314.toInt()
    const val COLOR_LIGHT: Int = 0xFFFBF9F7.toInt()

    const val THEME_DARK: String = "dark"
    const val THEME_LIGHT: String = "light"

    const val BG_DARK_HEX: String = "#131314"
    const val BG_LIGHT_HEX: String = "#FBF9F7"
    const val FG_DARK_HEX: String = "#E3E3E3"
    const val FG_LIGHT_HEX: String = "#000000"
}
