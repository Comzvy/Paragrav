package com.paragrav.util

import android.net.Uri

/** Exact loopback HTTP origin for the embedded core UI; a loopback hostname alone is not trusted. */
object TrustedCoreOrigin {

    @JvmStatic
    fun matches(uri: Uri?, expectedPort: Int): Boolean {
        return uri != null &&
            "http".equals(uri.scheme, ignoreCase = true) &&
            "127.0.0.1" == uri.host &&
            uri.userInfo == null &&
            uri.port == expectedPort
    }
}
