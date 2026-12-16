package com.paragrav.util

import java.util.HashMap
import java.util.Locale

/** Minimal extension-to-MIME mapping for the loopback asset server. */
object MimeTypes {

    private val EXT_TO_MIME: HashMap<String, String> = HashMap<String, String>(32).apply {
        put("js", "application/javascript")
        put("mjs", "application/javascript")
        put("css", "text/css")
        put("html", "text/html")
        put("htm", "text/html")
        put("json", "application/json")
        put("png", "image/png")
        put("jpg", "image/jpeg")
        put("jpeg", "image/jpeg")
        put("svg", "image/svg+xml")
        put("webp", "image/webp")
        put("gif", "image/gif")
        put("ico", "image/x-icon")
        put("mp3", "audio/mpeg")
        put("wav", "audio/wav")
        put("woff2", "font/woff2")
        put("woff", "font/woff")
        put("ttf", "font/ttf")
    }

    @JvmStatic
    fun isTextMime(mime: String?): Boolean {
        if (mime == null) {
            return false
        }
        return mime.startsWith("text/")
            || mime == "application/javascript"
            || mime == "application/json"
            || mime == "image/svg+xml"
    }

    @JvmStatic
    fun getMimeType(name: String?): String {
        if (name == null) {
            return "application/octet-stream"
        }
        val dot = name.lastIndexOf('.')
        if (dot < 0 || dot == name.length - 1) {
            return "application/octet-stream"
        }
        val ext = name.substring(dot + 1).lowercase(Locale.US)
        return EXT_TO_MIME[ext] ?: "application/octet-stream"
    }
}
