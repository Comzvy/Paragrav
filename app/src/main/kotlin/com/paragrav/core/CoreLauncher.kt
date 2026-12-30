package com.paragrav.core

import android.os.Handler
import android.os.Looper
import android.util.Log
import com.paragrav.ai.CloudCodeHybridProxy
import com.paragrav.nativebridge.AgyNative
import com.paragrav.runtime.RuntimeManager
import com.paragrav.util.ProcessUtils
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.nio.charset.StandardCharsets
import java.util.concurrent.atomic.AtomicBoolean

/** Installs (phase 1 + phase 2) then launches the patched core process. */
object CoreLauncher {

    private const val TAG = "CoreLauncher"

    private fun isAllDigits(s: String): Boolean {
        if (s.isEmpty()) return false
        for (i in 0 until s.length) {
            val c = s[i]
            if (c < '0' || c > '9') return false
        }
        return true
    }

    /**
     * Checks whether a `/proc/<pid>/cmdline` buffer (NUL-delimited argv) belongs to an actual
     * embedded `language_server` binary rather than an unrelated utility (e.g. `grep` or `tar`)
     * that merely mentions `language_server` in an argument.
     */
    @JvmStatic
    internal fun isCoreCmdline(buf: ByteArray, len: Int): Boolean {
        if (len <= 0) return false
        val limit = minOf(len, buf.size)
        val args = ArrayList<String>(8)
        var start = 0
        for (i in 0 until limit) {
            if (buf[i].toInt() == 0) {
                if (i > start) {
                    args.add(String(buf, start, i - start, StandardCharsets.ISO_8859_1))
                }
                start = i + 1
                if (args.size >= 16) break
            }
        }
        if (start < limit && args.size < 16) {
            args.add(String(buf, start, limit - start, StandardCharsets.ISO_8859_1))
        }
        if (args.isEmpty()) return false
        val base0 = args[0].substringAfterLast('/')
        if (isCoreExecutableName(base0)) return true
        // Loader / dynamic linker invocation: skip loader flags (--library-path, --preload, etc.)
        // before checking the target binary executable name.
        if (isLoaderExecutableName(base0) && args.size > 1) {
            var idx = 1
            while (idx < args.size) {
                val arg = args[idx]
                if (arg == "--") {
                    idx++
                    if (idx < args.size) {
                        return isCoreExecutableName(args[idx].substringAfterLast('/'))
                    }
                    return false
                }
                if (arg == "--library-path" || arg == "--preload" || arg == "--inhibit-rpath" || arg == "--argv0") {
                    idx += 2
                    continue
                }
                if (arg.startsWith("-")) {
                    idx++
                    continue
                }
                return isCoreExecutableName(arg.substringAfterLast('/'))
            }
        }
        return false
    }

    private fun isCoreExecutableName(basename: String): Boolean {
        if (basename.isEmpty()) return false
        return basename.startsWith("language_server") ||
            basename.startsWith("liblanguage_server") ||
            basename == "agy-core"
    }

    private fun isLoaderExecutableName(basename: String): Boolean {
        if (basename.isEmpty()) return false
        return basename == "linker" ||
            basename == "linker64" ||
            basename == "libloader.so" ||
            basename == "loader" ||
            basename.startsWith("ld-linux") ||
            basename.startsWith("ld-musl") ||
            basename.startsWith("libagy_loader")
    }

    /** Terminate any leftover orphan core processes from previous sessions to prevent EADDRINUSE on fixed ports. */
    @JvmStatic
    fun killOrphanCoreProcesses() {
        val myPid = android.os.Process.myPid()
        if (AgyNative.isAvailable()) {
            if (AgyNative.nativeKillOrphanCores(myPid)) {
                ProcessUtils.sleep(200)
            }
            return
        }
        val procDir = File("/proc")
        val entries = procDir.listFiles() ?: return
        val buf = ByteArray(512)
        var killedAny = false
        for (entry in entries) {
            val name = entry.name
            if (!isAllDigits(name)) continue
            try {
                val pid = name.toInt()
                if (pid == myPid) continue
                val cmdlineFile = File(entry, "cmdline")
                if (!cmdlineFile.canRead()) continue
                val n = FileInputStream(cmdlineFile).use { fis -> fis.read(buf) }
                if (n > 0 && isCoreCmdline(buf, n)) {
                    Log.w(TAG, "Terminating orphan core process (PID $pid)")
                    android.os.Process.sendSignal(pid, android.os.Process.SIGNAL_KILL)
                    killedAny = true
                }
            } catch (_: Exception) {
            }
        }
        if (killedAny) {
            ProcessUtils.sleep(200)
        }
    }

    /**
     * Returns `true` if `port` falls inside Paragrav's (`45257..45272`) or the legacy
     * (`45157..45172`) reserved loopback service port blocks.
     */
    @JvmStatic
    fun isReservedLoopbackPort(port: Int): Boolean =
        (port in 45257..45272) || (port in 45157..45172)

    @JvmStatic
    internal fun canBindLoopbackPort(port: Int): Boolean {
        if (port !in 1..65535) return false
        return try {
            ServerSocket().use { ss ->
                ss.reuseAddress = false
                ss.bind(InetSocketAddress("127.0.0.1", port), 1)
                true
            }
        } catch (_: IOException) {
            false
        }
    }

    /**
     * Probes `preferredPort` on `127.0.0.1` (`SO_REUSEADDR = false`); returns `preferredPort`
     * when available, or selects a free OS-assigned loopback port outside reserved blocks
     * (`45257..45272` and `45157..45172`, up to 16 attempts) when another UID/app holds it.
     */
    @JvmStatic
    @Throws(IOException::class)
    fun resolveAvailableHttpsPort(preferredPort: Int): Int {
        if (preferredPort in 1..65535 && canBindLoopbackPort(preferredPort)) {
            return preferredPort
        }
        val loopback = InetAddress.getByName("127.0.0.1")
        val heldRejected = ArrayList<ServerSocket>(4)
        try {
            for (attempt in 0 until 48) {
                val candidateSocket = ServerSocket(0, 1, loopback)
                val candidatePort = candidateSocket.localPort
                if (candidatePort > 0 &&
                    candidatePort != preferredPort &&
                    !isReservedLoopbackPort(candidatePort)
                ) {
                    candidateSocket.close()
                    return candidatePort
                }
                heldRejected.add(candidateSocket)
            }
            throw IOException("Unable to allocate non-reserved loopback port after 48 attempts")
        } finally {
            for (s in heldRejected) {
                try {
                    s.close()
                } catch (_: IOException) {
                }
            }
        }
    }

    @JvmStatic
    @Throws(IOException::class)
    fun launch(runtime: RuntimeManager, filesDir: File): Process {
        // Pre-flight: kill any zombie/orphan core instances to release the fixed loopback port
        killOrphanCoreProcesses()

        // Phase 1 only: extract + verify the core (fail-closed, throws on
        // corruption) and return. Never wait on the ~90 MB bionic env here.
        runtime.installCore()
        // Phase 2: defer env toolchain + bridge refresh until after first interactive
        // UI paint (with a 5s fallback for headless service boots) so background I/O
        // never competes with cold startup.
        val mainHandler = Handler(Looper.getMainLooper())
        val envInstallTriggered = AtomicBoolean(false)
        lateinit var triggerEnvInstall: Runnable
        triggerEnvInstall = Runnable {
            if (envInstallTriggered.compareAndSet(false, true)) {
                mainHandler.removeCallbacks(triggerEnvInstall)
                runtime.installEnvInBackground()
            }
        }
        CoreRuntimeState.runAfterFirstPaint {
            mainHandler.postDelayed(triggerEnvInstall, 350L)
        }
        mainHandler.postDelayed(triggerEnvInstall, 5000L)

        // Probe preferred port right before building coreCommand so side-by-side apps under
        // another UID occupying preferredPort transparently shift onto a free loopback port.
        val preferredPort = runtime.getConfiguredHttpsPort()
        val chosenPort = resolveAvailableHttpsPort(preferredPort)
        if (chosenPort != preferredPort) {
            Log.w(
                TAG,
                "Preferred core HTTPS port $preferredPort is occupied on 127.0.0.1; " +
                    "falling back to 127.0.0.1:$chosenPort"
            )
        }
        runtime.setActiveHttpsPort(chosenPort)
        CoreRuntimeState.httpsPort = chosenPort

        val useLocalCloudCodeProxy = CloudCodeHybridProxy.resolveAndRecordLaunchProxyMode(runtime.appContext())
        val pb = ProcessBuilder(*runtime.coreCommand(useLocalCloudCodeProxy))
        pb.directory(filesDir)
        pb.redirectErrorStream(true)
        runtime.applyEnvironment(pb, useLocalCloudCodeProxy)
        val proc = pb.start()
        val hubSecret = runtime.getHubAuthSecret()
        if (hubSecret.isNotEmpty()) {
            try {
                val stdin = proc.outputStream
                stdin.write((hubSecret + "\n").toByteArray(StandardCharsets.UTF_8))
                stdin.flush()
                // Keep stdin open: language_server monitors stdin for parent EOF.
            } catch (e: IOException) {
                Log.w(TAG, "Failed to write hub auth secret to core stdin", e)
            }
        }
        // Finalized port + extracted web bundle are now locked in and language_server is
        // booting: notify MainActivity immediately so WebView streams/parses CSS & JS in parallel.
        CoreRuntimeState.markCoreLaunched(chosenPort)
        return proc
    }
}
