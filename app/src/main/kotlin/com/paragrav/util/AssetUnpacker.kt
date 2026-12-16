package com.paragrav.util

import android.content.res.AssetManager
import java.io.File
import java.io.FileOutputStream
import java.io.IOException

/** Recursively copies an asset tree onto the filesystem. */
object AssetUnpacker {

    /**
     * Copies `assetDir` into `dest`. A leaf asset (no children) is written as a
     * file; a directory is created and recursed. Mirrors the structure-driven
     * walk used by both the runtime and env installers.
     */
    @JvmStatic
    @Throws(IOException::class)
    fun copyTree(assets: AssetManager, assetDir: String, dest: File) {
        val children = assets.list(assetDir)
        if (children == null || children.isEmpty()) {
            copyFile(assets, assetDir, dest)
            return
        }
        if (!dest.isDirectory && !dest.mkdirs() && !dest.isDirectory) {
            throw IOException("cannot create $dest")
        }
        for (child in children) {
            copyTree(assets, "$assetDir/$child", File(dest, child))
        }
    }

    /**
     * Top-level unpack: refuses an empty/missing asset tree (fail-closed), then
     * delegates to [copyTree].
     */
    @JvmStatic
    @Throws(IOException::class)
    fun unpackTree(assets: AssetManager, assetDir: String, destDir: File) {
        val children = assets.list(assetDir)
        if (children == null || children.isEmpty()) {
            throw IOException("asset tree missing or empty: $assetDir")
        }
        if (!destDir.exists() && !destDir.mkdirs()) {
            throw IOException("cannot create $destDir")
        }
        copyTree(assets, assetDir, destDir)
    }

    @JvmStatic
    @Throws(IOException::class)
    fun copyFile(assets: AssetManager, assetPath: String, dest: File) {
        val parent = dest.parentFile
        if (parent != null && !parent.exists() && !parent.mkdirs()) {
            throw IOException("cannot create $parent")
        }
        assets.open(assetPath).use { input ->
            FileOutputStream(dest).use { out ->
                IoUtil.pipe(input, out)
            }
        }
    }
}
