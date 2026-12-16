package com.paragrav.install

import android.content.res.AssetManager
import android.util.Log
import com.paragrav.util.FileModeUtil
import java.io.File
import java.io.IOException

/** Installs the bundled bus scripts under libexec/bus. */
object BusInstaller {

    private const val TAG = "BusInstaller"

    @JvmStatic
    fun install(assets: AssetManager, prefix: File) {
        val children = try {
            assets.list(EnvPaths.ASSET_BUS)
        } catch (e: IOException) {
            Log.w(TAG, "cannot list assets/${EnvPaths.ASSET_BUS}: $e")
            return
        }
        if (children == null || children.isEmpty()) {
            Log.w(TAG, "no assets/${EnvPaths.ASSET_BUS} tree; skipping bus install")
            return
        }
        val busDir = File(prefix, "libexec/bus")
        OverlayCopier.copyTree(assets, EnvPaths.ASSET_BUS, busDir)
        val busSh = File(busDir, "bus.sh")
        if (busSh.isFile) {
            FileModeUtil.setExec(busSh)
        } else {
            Log.w(TAG, "bus.sh missing after install: $busSh")
        }
        Log.i(TAG, "bus installed: $busDir")
    }
}
