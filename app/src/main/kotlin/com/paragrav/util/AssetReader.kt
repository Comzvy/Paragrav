package com.paragrav.util

import android.content.Context

/** Reads an asset into memory as a string. Returns null on any failure. */
object AssetReader {

    @JvmStatic
    fun readString(context: Context, assetPath: String): String? {
        return try {
            context.assets.open(assetPath).use { input ->
                IoUtil.readAll(input, "UTF-8")
            }
        } catch (_: Exception) {
            null
        }
    }
}
