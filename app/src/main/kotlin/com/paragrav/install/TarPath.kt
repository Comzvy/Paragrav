package com.paragrav.install

/** Normalizes a tar entry name into a safe relative path (null = reject). */
object TarPath {

    @JvmStatic
    fun normalize(rawName: String?): String? {
        if (rawName == null || rawName.indexOf('\u0000') >= 0) {
            return null
        }
        var name = rawName.replace('\\', '/')
        if (name.startsWith("/")) {
            return null
        }
        while (name.startsWith("./")) {
            name = name.substring(2)
        }
        if (name.isEmpty() || "." == name) {
            return ""
        }
        val sb = StringBuilder(name.length)
        var start = 0
        val len = name.length
        while (start <= len) {
            var end = name.indexOf('/', start)
            if (end < 0) {
                end = len
            }
            val partLen = end - start
            if (partLen == 2 && name[start] == '.' && name[start + 1] == '.') {
                return null
            }
            if (partLen > 0 && !(partLen == 1 && name[start] == '.')) {
                if (sb.isNotEmpty()) {
                    sb.append('/')
                }
                sb.append(name, start, end)
            }
            start = end + 1
        }
        return sb.toString()
    }
}
