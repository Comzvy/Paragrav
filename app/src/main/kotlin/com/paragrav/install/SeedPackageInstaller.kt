package com.paragrav.install

import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.util.Log
import com.paragrav.ai.AiModelManager
import com.paragrav.util.AtomicFileWriter
import com.paragrav.util.IoUtil
import com.paragrav.util.ProcessUtils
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
    internal const val LOCK_REL_PATH = "var/lib/pkg/.pkg-seed.lock"
    private val LOCK_STALE_MS: Long = TimeUnit.MINUTES.toMillis(25)
    private const val LOCK_WAIT_MS: Long = 90_000L

    /** Maps Termux package names to the primary binary installed in `$PREFIX/bin`. */
    @JvmStatic
    internal fun resolveExecutableName(packageName: String): String = when (packageName) {
        "python" -> "python3"
        "nodejs", "nodejs-lts", "nodejs-current" -> "node"
        else -> packageName
    }

    /** Configures loopback SystemGateway proxy vars so pure-Go `agy-pkg` uses Android DNS. */
    @JvmStatic
    internal fun applyProxyEnv(env: MutableMap<String, String>, gatewayPort: Int, gatewayToken: String? = null) {
        if (gatewayPort !in 1..65535) return
        val proxyUrl = com.paragrav.gateway.SystemGatewayServer.buildAuthenticatedProxyUrl(gatewayPort, gatewayToken)
        val noProxy = "127.0.0.1,localhost,::1"
        if (env["HTTP_PROXY"].isNullOrBlank()) env["HTTP_PROXY"] = proxyUrl
        if (env["http_proxy"].isNullOrBlank()) env["http_proxy"] = proxyUrl
        if (env["HTTPS_PROXY"].isNullOrBlank()) env["HTTPS_PROXY"] = proxyUrl
        if (env["https_proxy"].isNullOrBlank()) env["https_proxy"] = proxyUrl
        if (env["NO_PROXY"].isNullOrBlank()) env["NO_PROXY"] = noProxy
        if (env["no_proxy"].isNullOrBlank()) env["no_proxy"] = noProxy
    }

    /** Fast filesystem check for whether any default seed package is not yet present in `$PREFIX/bin`. */
    @JvmStatic
    fun hasPendingSeeds(prefix: File, packages: List<String>?): Boolean {
        if (packages.isNullOrEmpty()) return false
        for (packageName in packages) {
            val binary = File(prefix, "bin/${resolveExecutableName(packageName)}")
            if (!binary.isFile) {
                return true
            }
        }
        return false
    }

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
        var stateDirty = false
        for (packageName in packages) {
            val expectedBinary = File(prefix, "bin/${resolveExecutableName(packageName)}")
            if (state.getProperty("$packageName.status") == "ready" &&
                !state.containsKey("$packageName.lastAttempt") &&
                expectedBinary.isFile &&
                expectedBinary.canExecute()
            ) {
                continue
            }
            if (isPackageAvailable(context, prefix, packageName, logFile)) {
                if (state.getProperty("$packageName.status") != "ready" ||
                    state.containsKey("$packageName.lastAttempt")
                ) {
                    state.setProperty("$packageName.status", "ready")
                    state.remove("$packageName.lastAttempt")
                    stateDirty = true
                }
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
                stateDirty = false
                Log.i(TAG, "$packageName is a default seed; waiting for a network connection")
                continue
            }

            if (!acquireSeedLock(prefix)) {
                Log.i(TAG, "$packageName install skipped: another pkg seed install is active")
                continue
            }
            try {
                // Re-check inside lock in case on-demand runtime/bin/node already installed it.
                if (isPackageAvailable(context, prefix, packageName, logFile)) {
                    state.setProperty("$packageName.status", "ready")
                    state.remove("$packageName.lastAttempt")
                    writeState(stateFile, state)
                    stateDirty = false
                    changed = true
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
                stateDirty = false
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
            } finally {
                releaseSeedLock(prefix)
            }
        }
        if (stateDirty) {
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
            val redirected = ProcessUtils.redirectOutputAppend(builder, logFile)
            val env = builder.environment()
            env["PREFIX"] = prefix.absolutePath
            env["HOME"] = home.absolutePath
            env["TMPDIR"] = tmp.absolutePath
            env["PATH"] = "${File(prefix, "bin").absolutePath}:/system/bin"
            env["LD_LIBRARY_PATH"] = File(prefix, "lib").absolutePath
            val preload = File(prefix, "lib/libtermux-exec.so")
            if (preload.isFile && EnvPaths.shouldUseTermuxExecPreload()) {
                val paragravExec = File(prefix, "lib/libparagrav-exec.so")
                env["LD_PRELOAD"] = if (paragravExec.isFile) {
                    "${paragravExec.absolutePath}:${preload.absolutePath}"
                } else {
                    preload.absolutePath
                }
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
            applyProxyEnv(
                env,
                AiModelManager.resolveGatewayPort(context),
                AiModelManager.readPublishedGatewayToken(context.filesDir),
            )
            process = builder.start()
            IoUtil.closeQuietly(process.outputStream)
            val drainer = if (redirected) {
                null
            } else {
                ProcessUtils.drainMergedOutputToFile(process, logFile, "AgySeedPkgDrain")
            }
            if (!ProcessUtils.waitFor(process, COMMAND_TIMEOUT_MINUTES, TimeUnit.MINUTES)) {
                ProcessUtils.destroyForciblyCompat(process)
                ProcessUtils.joinQuietly(drainer, 1000L)
                appendLog(logFile, "\n[AGY] timed out running: $command\n")
                return false
            }
            ProcessUtils.joinQuietly(drainer, 1000L)
            val result = process.exitValue()
            if (result != 0) {
                appendLog(logFile, "\n[AGY] exit=$result command=$command\n")
            }
            result == 0
        } catch (e: Exception) {
            ProcessUtils.destroyForciblyCompat(process)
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
        val executable = resolveExecutableName(packageName)
        val binary = File(prefix, "bin/$executable")
        if (!binary.isFile) {
            return false
        }
        var process: Process? = null
        return try {
            val builder = ProcessBuilder(binary.absolutePath, "--version")
            builder.directory(context.filesDir)
            builder.redirectErrorStream(true)
            val redirected = ProcessUtils.redirectOutputAppend(builder, logFile)
            val env = builder.environment()
            env["PREFIX"] = prefix.absolutePath
            env["HOME"] = File(context.filesDir, "home").absolutePath
            env["PATH"] = "${File(prefix, "bin").absolutePath}:/system/bin"
            env["LD_LIBRARY_PATH"] = File(prefix, "lib").absolutePath
            val preload = File(prefix, "lib/libtermux-exec.so")
            if (preload.isFile && EnvPaths.shouldUseTermuxExecPreload()) {
                val paragravExec = File(prefix, "lib/libparagrav-exec.so")
                env["LD_PRELOAD"] = if (paragravExec.isFile) {
                    "${paragravExec.absolutePath}:${preload.absolutePath}"
                } else {
                    preload.absolutePath
                }
            } else {
                env.remove("LD_PRELOAD")
            }
            process = builder.start()
            IoUtil.closeQuietly(process.outputStream)
            val drainer = if (redirected) {
                null
            } else {
                ProcessUtils.drainMergedOutputToFile(process, logFile, "AgySeedVerDrain")
            }
            if (!ProcessUtils.waitFor(process, 10, TimeUnit.SECONDS)) {
                ProcessUtils.destroyForciblyCompat(process)
                ProcessUtils.joinQuietly(drainer, 1000L)
                return false
            }
            ProcessUtils.joinQuietly(drainer, 1000L)
            process.exitValue() == 0
        } catch (_: Exception) {
            ProcessUtils.destroyForciblyCompat(process)
            false
        }
    }

    @Suppress("DEPRECATION")
    private fun hasNetwork(context: Context): Boolean {
        return try {
            val manager = context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
                ?: return false
            val activeNet = manager.activeNetwork
            if (activeNet != null) {
                val caps = manager.getNetworkCapabilities(activeNet)
                if (caps != null) {
                    return caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                }
            }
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

    private fun acquireSeedLock(prefix: File): Boolean {
        val lockDir = File(prefix, LOCK_REL_PATH)
        lockDir.parentFile?.mkdirs()
        val deadline = System.currentTimeMillis() + LOCK_WAIT_MS
        while (true) {
            if (lockDir.mkdir()) {
                writeLockOwnerPid(lockDir)
                return true
            }
            if (isStaleLock(lockDir)) {
                deleteLockDir(lockDir)
                if (lockDir.mkdir()) {
                    writeLockOwnerPid(lockDir)
                    return true
                }
            }
            if (System.currentTimeMillis() >= deadline) {
                return false
            }
            try {
                Thread.sleep(500L)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
                return false
            }
        }
    }

    private fun releaseSeedLock(prefix: File) {
        deleteLockDir(File(prefix, LOCK_REL_PATH))
    }

    private fun writeLockOwnerPid(lockDir: File) {
        try {
            val pid = android.os.Process.myPid()
            AtomicFileWriter.writeText(File(lockDir, "pid"), "$pid\n")
        } catch (_: Throwable) {
        }
    }

    private fun isStaleLock(lockDir: File): Boolean {
        if (!lockDir.exists()) return false
        val pidFile = File(lockDir, "pid")
        if (pidFile.isFile) {
            val pidText = try {
                FileInputStream(pidFile).use { String(it.readBytes(), StandardCharsets.UTF_8).trim() }
            } catch (_: Exception) {
                ""
            }
            val pid = pidText.toIntOrNull()
            if (pid != null && pid > 0) {
                val procEntry = File("/proc/$pid")
                if (!procEntry.exists()) {
                    return true
                }
            }
        }
        val ageMs = System.currentTimeMillis() - lockDir.lastModified()
        return ageMs > LOCK_STALE_MS
    }

    private fun deleteLockDir(lockDir: File) {
        try {
            File(lockDir, "pid").delete()
            lockDir.delete()
        } catch (_: Throwable) {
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
