package com.paragrav.runtime

import android.content.Context
import android.util.Log
import com.paragrav.install.EnvPaths
import com.paragrav.net.DnsCollector
import com.paragrav.util.AtomicFileWriter
import java.io.File

/**
 * The core reads "etc//resolv.conf" (cwd = getFilesDir()). Android has no
 * /etc/resolv.conf, so materialize one plus a minimal hosts file. Both are
 * written atomically so the core never sees a half-written resolv.conf.
 */
object NetworkConfigWriter {

    private const val TAG = "NetworkConfigWriter"

    @JvmStatic
    fun write(appContext: Context) {
        val filesDir = appContext.filesDir
        val etc = File(filesDir, "etc")
        if (!etc.exists() && !etc.mkdirs()) {
            Log.w(TAG, "cannot create $etc")
            return
        }
        val servers = DnsCollector.collectDnsServers(appContext)
        val resolv = StringBuilder(64 + servers.size * 28)
        resolv.append("options timeout:1 attempts:1 rotate\n")
        for (ip in servers) {
            resolv.append("nameserver ").append(ip).append('\n')
        }
        val resolvText = resolv.toString()
        AtomicFileWriter.writeTextIfChanged(File(etc, "resolv.conf"), resolvText)
        AtomicFileWriter.writeTextIfChanged(File(etc, "hosts"), "127.0.0.1 localhost\n")

        val prefixEtc = File(filesDir, "${EnvPaths.PREFIX_DIR}/etc")
        if (prefixEtc.isDirectory) {
            AtomicFileWriter.writeTextIfChanged(File(prefixEtc, "resolv.conf"), resolvText)
        }
    }
}
