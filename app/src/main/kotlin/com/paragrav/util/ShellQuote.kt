package com.paragrav.util

/** POSIX single-quote a value unless it is already shell-safe. */
object ShellQuote {

    @JvmStatic
    fun quote(value: String): String {
        if (isShellSafe(value)) {
            return value
        }
        return "'" + value.replace("'", "'\\''") + "'"
    }

    private fun isShellSafe(value: String): Boolean {
        if (value.isEmpty()) {
            return false
        }
        for (i in 0 until value.length) {
            val c = value[i]
            val safe = (c in 'A'..'Z') ||
                (c in 'a'..'z') ||
                (c in '0'..'9') ||
                c == '_' || c == '.' || c == '/' || c == ':' || c == '=' || c == '+' || c == '-'
            if (!safe) {
                return false
            }
        }
        return true
    }
}
