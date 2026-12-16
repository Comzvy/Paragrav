package com.paragrav.install

import android.content.res.AssetManager
import com.paragrav.util.AssetUnpacker
import java.io.File
import java.io.IOException

/** Copies asset overlay/pkg/bus trees over the install prefix (fail-closed). */
object OverlayCopier {

    /** Overlay is required: a missing/empty asset tree throws. */
    @JvmStatic
    fun overlay(assets: AssetManager, assetDir: String, prefix: File) {
        val children = list(assets, assetDir)
        if (children == null || children.isEmpty()) {
            throw IllegalStateException("missing/empty asset tree: $assetDir")
        }
        copyTree(assets, assetDir, prefix)
    }

    @JvmStatic
    fun copyTree(assets: AssetManager, assetDir: String, dest: File) {
        try {
            AssetUnpacker.copyTree(assets, assetDir, dest)
        } catch (e: IOException) {
            throw IllegalStateException("cannot copy asset tree $assetDir: ${e.message}", e)
        }
    }

    @JvmStatic
    fun copyFile(assets: AssetManager, asset: String, dest: File) {
        try {
            AssetUnpacker.copyFile(assets, asset, dest)
        } catch (e: IOException) {
            throw IllegalStateException("cannot copy asset $asset -> $dest", e)
        }
    }

    /** Lists an asset dir, wrapping IOException the way the installer expects. */
    @JvmStatic
    fun list(assets: AssetManager, assetDir: String): Array<String>? {
        return try {
            assets.list(assetDir)
        } catch (e: IOException) {
            throw IllegalStateException("cannot list asset $assetDir: ${e.message}", e)
        }
    }
}
