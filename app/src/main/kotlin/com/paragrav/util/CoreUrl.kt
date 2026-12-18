package com.paragrav.util

/** Builds the core's loopback HTTP URLs (v2.42.0+ uses ephemeral TLS on HTTPS and identical mux on HTTP). */
object CoreUrl {

    @JvmStatic
    fun startUrl(port: Int): String = "http://127.0.0.1:$port/"

    @JvmStatic
    fun startUrl(port: Int, csrfToken: String?): String {
        val url = startUrl(port)
        return if (csrfToken == null) url else "$url?csrf_token=$csrfToken"
    }

    @JvmStatic
    fun baseUrl(port: Int): String = "http://127.0.0.1:$port"
}
