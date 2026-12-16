package com.paragrav.install

import android.content.Context
import android.net.ConnectivityManager
import android.util.Log
import com.paragrav.util.AtomicFileWriter
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.nio.charset.StandardCharsets
import java.util.ArrayList
import java.util.Properties
import java.util.concurrent.TimeUnit

/** Best-effort installation of declared default packages from the Termux repository. */
object SeedPackageInstaller {

    private const val TAG = "SeedPackageInstaller"
    private val RETRY_BACKOFF_MS: Long = TimeUnit.HOURS.toMillis(6)
    private const val COMMAND_TIMEOUT_MINUTES: Long = 20L
    private const val STATE_NAME = ".agy-env-seeds.properties"

    /**
     * Installs missing default packages without making the core depend on network
     * availability. Returns true if package contents changed and bridges should refresh.
     */
    @JvmStatic
    fun installDefaults(context: Context, prefix: File, packages: List<String>?): Boolean {
        if (packages.isNullOrEmpty()) {
            return false
        }
        val stateFile = File(context.filesDir, STATE_NAME)
        val state = readState(stateFile)
        val logFile = File(context.filesDir, "env-seed-install.log")
        if (logFile.isFile && logFile.length() > (1L shl 20)) {
            // Keep diagnostic output bounded across retry attempts.
            logFile.delete()
        }

        var changed = false
        var updated = false
        for (packageName in packages) {
            if (isPackageAvailable(context, prefix, packageName, logFile)) {
                state.setProperty("$packageName.status", "ready")
                continue
            }
            val lastAttempt = parseLong(state.getProperty("$packageName.lastAttempt"))
            val now = System.currentTimeMillis()
            if (lastAttempt > 0 && now - lastAttempt < RETRY_BACKOFF_MS) {
                Log.i(TAG, "$packageName install deferred by retry backoff")
                continue
            }
            if (!hasNetwork(context)) {
                state.setProperty("$packageName.status", "pending-network")
                writeState(stateFile, state)
                Log.i(TAG, "$packageName is a default seed; waiting for a network connection")
                continue
            }

            if (!updated) {
                if (!runPkg(context, prefix, "update")) {
                    Log.w(TAG, "pkg update failed; aborting seed package installation")
                    break
                }
                updated = true
            }

            state.setProperty("$packageName.lastAttempt", now.toString())
            state.setProperty("$packageName.status", "installing")
            writeState(stateFile, state)
            val installed = runPkg(context, prefix, "install", packageName) &&
                isPackageAvailable(context, prefix, packageName, logFile)
            if (installed) {
                state.setProperty("$packageName.status", "ready")
                state.remove("$packageName.lastAttempt")
                changed = true
                Log.i(TAG, "default package installed: $packageName")
            } else {
                state.setProperty("$packageName.status", "pending-retry")
                Log.w(TAG, "default package not ready: $packageName; see $logFile")
            }
            writeState(stateFile, state)
        }
        return changed
    }

    private fun runPkg(context: Context, prefix: File, vararg args: String): Boolean {
        val pkg = File(prefix, "bin/pkg")
        if (!pkg.isFile) {
            Log.w(TAG, "pkg wrapper missing: $pkg")
            return false
        }
        val command = ArrayList<String>(args.size + 1)
        command.add(pkg.absolutePath)
        for (arg in args) {
            command.add(arg)
        }
        val logFile = File(context.filesDir, "env-seed-install.log")
        var process: Process? = null
        return try {
            val home = File(context.filesDir, "home")
            val tmp = File(prefix, "tmp")
            home.mkdirs()
            tmp.mkdirs()
            logFile.parentFile?.mkdirs()
            val builder = ProcessBuilder(command)
            builder.directory(context.filesDir)
            builder.redirectErrorStream(true)
            builder.redirectOutput(ProcessBuilder.Redirect.appendTo(logFile))
            val env = builder.environment()
            env["PREFIX"] = prefix.absolutePath
            env["HOME"] = home.absolutePath
            env["TMPDIR"] = tmp.absolutePath
            env["PATH"] = "${File(prefix, "bin").absolutePath}:/system/bin"
            env["LD_LIBRARY_PATH"] = File(prefix, "lib").absolutePath
            val preload = File(prefix, "lib/libtermux-exec.so")
            if (preload.isFile && EnvPaths.shouldUseTermuxExecPreload()) {
                env["LD_PRELOAD"] = preload.absolutePath
            } else {
                env.remove("LD_PRELOAD")
            }
            val certPem = File(prefix, "etc/tls/cert.pem").absolutePath
            env["SSL_CERT_FILE"] = certPem
            env["CURL_CA_BUNDLE"] = certPem
            env["OPENSSL_CONF"] = File(prefix, "etc/tls/openssl.cnf").absolutePath
            env["GIT_SSL_CAINFO"] = certPem
            env["AGY_APPLICATION_ID"] = context.packageName
            env["LANG"] = "C.UTF-8"
            process = builder.start()
            if (!process.waitFor(COMMAND_TIMEOUT_MINUTES, TimeUnit.MINUTES)) {
                process.destroyForcibly()
                appendLog(logFile, "\n[AGY] timed out running: $command\n")
                return false
            }
            val result = process.exitValue()
            if (result != 0) {
                appendLog(logFile, "\n[AGY] exit=$result command=$command\n")
            }
            result == 0
        } catch (e: Exception) {
            process?.destroyForcibly()
            appendLog(logFile, "\n[AGY] failed command=$command error=$e\n")
            Log.w(TAG, "cannot run pkg $command: ${e.message}")
            false
        }
    }

    private fun isPackageAvailable(
        context: Context,
        prefix: File,
        packageName: String,
        logFile: File
    ): Boolean {
        val executable = if ("python" == packageName) "python3" else packageName
        val binary = File(prefix, "bin/$executable")
        if (!binary.isFile) {
            return false
        }
        var process: Process? = null
        return try {
            val builder = ProcessBuilder(binary.absolutePath, "--version")
            builder.directory(context.filesDir)
            builder.redirectErrorStream(true)
            builder.redirectOutput(ProcessBuilder.Redirect.appendTo(logFile))
            val env = builder.environment()
            env["PREFIX"] = prefix.absolutePath
            env["HOME"] = File(context.filesDir, "home").absolutePath
            env["PATH"] = "${File(prefix, "bin").absolutePath}:/system/bin"
            env["LD_LIBRARY_PATH"] = File(prefix, "lib").absolutePath
            val preload = File(prefix, "lib/libtermux-exec.so")
            if (preload.isFile && EnvPaths.shouldUseTermuxExecPreload()) {
                env["LD_PRELOAD"] = preload.absolutePath
            } else {
                env.remove("LD_PRELOAD")
            }
            process = builder.start()
            if (!process.waitFor(10, TimeUnit.SECONDS)) {
                process.destroyForcibly()
                return false
            }
            process.exitValue() == 0
        } catch (_: Exception) {
            process?.destroyForcibly()
            false
        }
    }

    @Suppress("DEPRECATION")
    private fun hasNetwork(context: Context): Boolean {
        return try {
            val manager = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
                ?: return false
            val info = manager.activeNetworkInfo
            info != null && info.isConnected
        } catch (e: Exception) {
            Log.w(TAG, "cannot check network state: ${e.message}")
            false
        }
    }

    private fun readState(file: File): Properties {
        val properties = Properties()
        if (!file.isFile) {
            return properties
        }
        try {
            FileInputStream(file).use { input ->
                properties.load(input)
            }
        } catch (e: IOException) {
            Log.w(TAG, "cannot read seed state: ${e.message}")
        }
        return properties
    }

    private fun writeState(file: File, properties: Properties) {
        val content = StringBuilder()
        for (name in properties.stringPropertyNames()) {
            content.append(name).append('=').append(properties.getProperty(name)).append('\n')
        }
        AtomicFileWriter.writeText(file, content.toString())
    }

    private fun parseLong(value: String?): Long {
        if (value == null) return 0L
        return try {
            value.toLong()
        } catch (_: NumberFormatException) {
            0L
        }
    }

    private fun appendLog(file: File, message: String) {
        try {
            FileOutputStream(file, true).use { output ->
                output.write(message.toByteArray(StandardCharsets.UTF_8))
            }
        } catch (_: IOException) {
        }
    }
}
