package com.paragrav.util

import android.content.res.AssetManager
import java.io.IOException
import java.io.InputStream

/** Picks the first openable asset from an ordered candidate list. */
object AssetPicker {

    @JvmStatic
    fun pick(assets: AssetManager, vararg candidates: String): String? {
        for (asset in candidates) {
            try {
                val input: InputStream? = assets.open(asset)
                if (input != null) {
                    input.use {
                        return asset
                    }
                }
            } catch (_: IOException) {
                // try the next candidate
            }
        }
        return null
    }
}
