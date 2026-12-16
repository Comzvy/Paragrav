package com.paragrav.util

/** Builds the core's loopback https URLs. */
object CoreUrl {

    @JvmStatic
    fun startUrl(port: Int): String = "https://127.0.0.1:$port/"

    @JvmStatic
    fun startUrl(port: Int, csrfToken: String?): String {
        val url = startUrl(port)
        return if (csrfToken == null) url else "$url?csrf_token=$csrfToken"
    }

    @JvmStatic
    fun baseUrl(port: Int): String = "https://127.0.0.1:$port"
}
