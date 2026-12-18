package com.paragrav.ai.local

import android.content.Context
import android.os.Build
import android.system.Os
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URI
import java.net.URL
import java.security.MessageDigest
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean
import java.util.zip.ZipInputStream

/**
 * Manages on-demand installation, SHA-256 verification, and discovery of the official
 * Google AI Edge LiteRT-LM ARM64 native runtime (`libLiteRt.so`, `liblitertlm_jni.so`,
 * `libLiteRtClGlAccelerator.so`, plus Google Tensor / Qualcomm Hexagon / MediaTek APU
 * NPU dispatch & compiler plugins) under `$HOME/litert_runtime/lib/`.
 */
object LiteRtLmRuntimeStore {

    const val RUNTIME_VERSION = "0.20.1"
    const val LITERT_VERSION = "2.4.1"

    private const val CONNECT_TIMEOUT_MS = 15_000
    private const val READ_TIMEOUT_MS = 60_000
    private const val MAX_REDIRECTS = 5
    private const val MAX_AAR_BYTES = 64L * 1024L * 1024L
    private const val MODE_0755 = 0x1ED // POSIX 0755

    const val LIB_LITERT = "libLiteRt.so"
    const val LIB_LITERTLM_JNI = "liblitertlm_jni.so"
    const val LIB_GPU_ACCEL = "libLiteRtClGlAccelerator.so"

    const val LIB_NPU_GOOGLE_DISPATCH = "libLiteRtDispatch_GoogleTensor.so"
    const val LIB_NPU_GOOGLE_COMPILER = "libLiteRtCompilerPlugin_google_tensor.so"
    const val LIB_NPU_QUALCOMM_DISPATCH = "libLiteRtDispatch_Qualcomm.so"
    const val LIB_NPU_QUALCOMM_COMPILER = "libLiteRtCompilerPlugin_Qualcomm.so"
    const val LIB_NPU_MEDIATEK_DISPATCH = "libLiteRtDispatch_MediaTek.so"
    const val LIB_NPU_MEDIATEK_COMPILER = "libLiteRtCompilerPlugin_MediaTek.so"

    private val INSTALLING = AtomicBoolean(false)

    data class SoSpec(
        @JvmField val zipEntryPath: String,
        @JvmField val outputName: String,
        @JvmField val sha256: String
    )

    data class AarArtifactSpec(
        @JvmField val id: String,
        @JvmField val displayName: String,
        @JvmField val url: String,
        @JvmField val aarSha256: String,
        @JvmField val required: Boolean,
        @JvmField val vendor: String, // core | gpu | google | qualcomm | mediatek
        @JvmField val soEntries: List<SoSpec>
    )

    val PINNED_ARTIFACTS: List<AarArtifactSpec> = listOf(
        AarArtifactSpec(
            id = "litert",
            displayName = "LiteRT Core $LITERT_VERSION",
            url = "https://dl.google.com/dl/android/maven2/com/google/ai/edge/litert/litert/$LITERT_VERSION/litert-$LITERT_VERSION.aar",
            aarSha256 = "0d49ab9546289cba4fd3124fcb4fdec000b782735e666bed4941968e26e73373",
            required = true,
            vendor = "core",
            soEntries = listOf(
                SoSpec(
                    zipEntryPath = "jni/arm64-v8a/$LIB_LITERT",
                    outputName = LIB_LITERT,
                    sha256 = "5ec8af1570c2e9e150e0489f3bcdd15e1398ffa73999c3daa2eb5959dd5e5e88"
                )
            )
        ),
        AarArtifactSpec(
            id = "litertlm-android",
            displayName = "LiteRT-LM Engine $RUNTIME_VERSION",
            url = "https://dl.google.com/dl/android/maven2/com/google/ai/edge/litertlm/litertlm-android/$RUNTIME_VERSION/litertlm-android-$RUNTIME_VERSION.aar",
            aarSha256 = "39aadcadd85b1e3b21059b283b91f27bd61e0c27554ef224f97378523f927c6d",
            required = true,
            vendor = "core",
            soEntries = listOf(
                SoSpec(
                    zipEntryPath = "jni/arm64-v8a/$LIB_LITERTLM_JNI",
                    outputName = LIB_LITERTLM_JNI,
                    sha256 = "eea384a7433931094053a2a7c62d53c074e5caf25a5036e41c94e37e50f8860b"
                )
            )
        ),
        AarArtifactSpec(
            id = "litert-gpu",
            displayName = "LiteRT GPU Accelerator $LITERT_VERSION",
            url = "https://dl.google.com/dl/android/maven2/com/google/ai/edge/litert/litert-gpu/$LITERT_VERSION/litert-gpu-$LITERT_VERSION.aar",
            aarSha256 = "6364a5376c5e5634730dd3b937fc15826e3942ef5ceb7587be2a8b4b06fe6481",
            required = false,
            vendor = "gpu",
            soEntries = listOf(
                SoSpec(
                    zipEntryPath = "jni/arm64-v8a/$LIB_GPU_ACCEL",
                    outputName = LIB_GPU_ACCEL,
                    sha256 = "89e582f47e3d36c5bf5a644c063897d877c0ac2cafab45b1092ff1c8041aa859"
                )
            )
        ),
        AarArtifactSpec(
            id = "litert-npu-google-tensor",
            displayName = "Google Tensor NPU Runtime $LITERT_VERSION",
            url = "https://dl.google.com/dl/android/maven2/com/google/ai/edge/litert/litert-npu-runtime-google-tensor/$LITERT_VERSION/litert-npu-runtime-google-tensor-$LITERT_VERSION.aar",
            aarSha256 = "944aadafc6b362aa7fbb5467528d3d579c641e35cb056b5bbace854e816370a7",
            required = false,
            vendor = "google",
            soEntries = listOf(
                SoSpec(
                    zipEntryPath = "jni/arm64-v8a/$LIB_NPU_GOOGLE_DISPATCH",
                    outputName = LIB_NPU_GOOGLE_DISPATCH,
                    sha256 = "c46a85d4362d77d1ce81eec8d990a2597372a30f874b78b1ad2b2d72d2a4874b"
                ),
                SoSpec(
                    zipEntryPath = "jni/arm64-v8a/$LIB_NPU_GOOGLE_COMPILER",
                    outputName = LIB_NPU_GOOGLE_COMPILER,
                    sha256 = "4c4fbbde808427f1dcc8ba230a331e2193a09116864f814adc27f8d129a18503"
                )
            )
        ),
        AarArtifactSpec(
            id = "litert-npu-qualcomm",
            displayName = "Qualcomm Hexagon NPU Runtime $LITERT_VERSION",
            url = "https://dl.google.com/dl/android/maven2/com/google/ai/edge/litert/litert-npu-runtime-qualcomm/$LITERT_VERSION/litert-npu-runtime-qualcomm-$LITERT_VERSION.aar",
            aarSha256 = "bcdb085afef54baea3624fa6effc98c0535a06aad97e969f7e87b25303e8599d",
            required = false,
            vendor = "qualcomm",
            soEntries = listOf(
                SoSpec(
                    zipEntryPath = "jni/arm64-v8a/$LIB_NPU_QUALCOMM_DISPATCH",
                    outputName = LIB_NPU_QUALCOMM_DISPATCH,
                    sha256 = "a5cdbc8da207eae2f9822fe6b19c61a8d26a584dbc71bb7a986b82195887a74e"
                ),
                SoSpec(
                    zipEntryPath = "jni/arm64-v8a/$LIB_NPU_QUALCOMM_COMPILER",
                    outputName = LIB_NPU_QUALCOMM_COMPILER,
                    sha256 = "745fe1a13e173950ad2520980728d138085b3c1cc945c7d729f527fc1e7abfab"
                )
            )
        ),
        AarArtifactSpec(
            id = "litert-npu-mediatek",
            displayName = "MediaTek NeuroPilot NPU Runtime $LITERT_VERSION",
            url = "https://dl.google.com/dl/android/maven2/com/google/ai/edge/litert/litert-npu-runtime-mediatek/$LITERT_VERSION/litert-npu-runtime-mediatek-$LITERT_VERSION.aar",
            aarSha256 = "9a9b1214b1cb5852a6f5cc9b019921eae3624af6715c289e01dc1fce12d674c3",
            required = false,
            vendor = "mediatek",
            soEntries = listOf(
                SoSpec(
                    zipEntryPath = "jni/arm64-v8a/$LIB_NPU_MEDIATEK_DISPATCH",
                    outputName = LIB_NPU_MEDIATEK_DISPATCH,
                    sha256 = "646334f5fba55f5bb61f3da5176cf2d48f1d69f316b228b4e63399c9d52a99d2"
                ),
                SoSpec(
                    zipEntryPath = "jni/arm64-v8a/$LIB_NPU_MEDIATEK_COMPILER",
                    outputName = LIB_NPU_MEDIATEK_COMPILER,
                    sha256 = "d008078c9a8d9927c7d0ba0e2f052e79c718edf03f7e9ea4333beb3d7e276279"
                )
            )
        )
    )

    @JvmStatic
    fun getRuntimeDir(ctx: Context): File = getRuntimeDir(ctx.filesDir)

    @JvmStatic
    internal fun getRuntimeDir(filesDir: File): File = File(filesDir, "litert_runtime")

    @JvmStatic
    fun getLibDir(ctx: Context): File = getLibDir(ctx.filesDir)

    @JvmStatic
    internal fun getLibDir(filesDir: File): File = File(getRuntimeDir(filesDir), "lib")

    @JvmStatic
    fun getCacheDir(ctx: Context): File {
        val dir = File(getRuntimeDir(ctx), "cache")
        if (!dir.exists()) {
            dir.mkdirs()
        }
        return dir
    }

    @JvmStatic
    fun getSymlinkDir(ctx: Context): File {
        val dir = File(getRuntimeDir(ctx), "links")
        if (!dir.exists()) {
            dir.mkdirs()
        }
        return dir
    }

    @JvmStatic
    fun isInstalling(): Boolean = INSTALLING.get()

    /**
     * Resolves the active directory holding `libLiteRt.so` and `liblitertlm_jni.so`,
     * preferring `$HOME/litert_runtime/lib` and falling back to APK `nativeLibraryDir`
     * if bundled.
     */
    @JvmStatic
    fun resolveInstalledLibDir(ctx: Context?): File? {
        if (ctx == null) return null
        val appLibDir = getLibDir(ctx)
        if (hasCoreLibraries(appLibDir)) {
            return appLibDir
        }
        val nativeDir = try {
            ctx.applicationInfo?.nativeLibraryDir?.let { File(it) }
        } catch (_: Throwable) {
            null
        }
        if (nativeDir != null && hasCoreLibraries(nativeDir)) {
            return nativeDir
        }
        return null
    }

    @JvmStatic
    internal fun hasCoreLibraries(libDir: File?): Boolean {
        if (libDir == null || !libDir.isDirectory) return false
        return File(libDir, LIB_LITERT).isFile && File(libDir, LIB_LITERTLM_JNI).isFile
    }

    @JvmStatic
    fun isInstalled(ctx: Context?): Boolean = resolveInstalledLibDir(ctx) != null

    @JvmStatic
    internal fun isInstalledIn(filesDir: File): Boolean = hasCoreLibraries(getLibDir(filesDir))

    @JvmStatic
    fun hasGpuAccelerator(ctx: Context?): Boolean {
        val dir = resolveInstalledLibDir(ctx) ?: return false
        return File(dir, LIB_GPU_ACCEL).isFile
    }

    @JvmStatic
    fun getInstalledNpuVendors(ctx: Context?): List<String> {
        val dir = resolveInstalledLibDir(ctx) ?: return emptyList()
        return getInstalledNpuVendors(dir)
    }

    @JvmStatic
    internal fun getInstalledNpuVendors(libDir: File?): List<String> {
        if (libDir == null || !libDir.isDirectory) return emptyList()
        val out = ArrayList<String>(3)
        if (File(libDir, LIB_NPU_GOOGLE_DISPATCH).isFile) out.add("google")
        if (File(libDir, LIB_NPU_QUALCOMM_DISPATCH).isFile) out.add("qualcomm")
        if (File(libDir, LIB_NPU_MEDIATEK_DISPATCH).isFile) out.add("mediatek")
        return out
    }

    @JvmStatic
    fun hasNpuDispatchForVendor(ctx: Context?, vendor: String?): Boolean {
        val dir = resolveInstalledLibDir(ctx) ?: return false
        return hasNpuDispatchForVendor(dir, vendor)
    }

    @JvmStatic
    internal fun hasNpuDispatchForVendor(libDir: File?, vendor: String?): Boolean {
        if (libDir == null || !libDir.isDirectory || vendor.isNullOrBlank()) return false
        val norm = vendor.trim().lowercase(Locale.US)
        return when (norm) {
            "google" -> File(libDir, LIB_NPU_GOOGLE_DISPATCH).isFile
            "qualcomm" -> File(libDir, LIB_NPU_QUALCOMM_DISPATCH).isFile
            "mediatek" -> File(libDir, LIB_NPU_MEDIATEK_DISPATCH).isFile
            else -> false
        }
    }

    @JvmStatic
    fun isAllowedMavenUrl(rawUrl: String?): Boolean {
        if (rawUrl.isNullOrBlank() || rawUrl.length > 1024) return false
        val uri = try {
            URI.create(rawUrl.trim())
        } catch (_: IllegalArgumentException) {
            return false
        }
        if (!"https".equals(uri.scheme, ignoreCase = true)) return false
        if (!uri.rawUserInfo.isNullOrEmpty()) return false
        val port = uri.port
        if (port != -1 && port != 443) return false
        val host = uri.host?.lowercase(Locale.US) ?: return false
        if (host != "dl.google.com") return false
        val path = uri.rawPath ?: return false
        return path.startsWith("/dl/android/maven2/com/google/ai/edge/")
    }

    @JvmStatic
    fun getStatusJson(ctx: Context?, hw: LocalAcceleratorDetector.NpuHardwareInfo): JSONObject {
        val out = JSONObject()
        try {
            val libDir = resolveInstalledLibDir(ctx)
            val installed = libDir != null
            val hasGpu = libDir != null && File(libDir, LIB_GPU_ACCEL).isFile
            val npuVendors = getInstalledNpuVendors(libDir)
            val vendorReady = hw.detected && npuVendors.contains(hw.vendor)

            out.put("installed", installed)
            out.put("installing", INSTALLING.get())
            out.put("version", RUNTIME_VERSION)
            out.put("litertVersion", LITERT_VERSION)
            out.put("libDir", libDir?.absolutePath ?: (ctx?.let { getLibDir(it).absolutePath } ?: ""))
            out.put("gpuReady", hasGpu)
            out.put("npuReady", vendorReady)
            val vendorsArr = JSONArray()
            for (v in npuVendors) vendorsArr.put(v)
            out.put("npuVendors", vendorsArr)
            out.put(
                "statusMessage",
                buildLiteRtStatusMessage(installed, hasGpu, vendorReady, hw)
            )
        } catch (_: Exception) {
        }
        return out
    }

    @JvmStatic
    internal fun buildLiteRtStatusMessage(
        installed: Boolean,
        hasGpu: Boolean,
        vendorNpuReady: Boolean,
        hw: LocalAcceleratorDetector.NpuHardwareInfo
    ): String {
        if (!installed) {
            return if (hw.detected && (hw.vendor == "google" || hw.vendor == "qualcomm" || hw.vendor == "mediatek")) {
                "Install LiteRT-LM runtime (~16 MB) to run .litertlm / .litert models on ${hw.name} NPU, GPU, or CPU."
            } else {
                "Install LiteRT-LM runtime (~16 MB) to run .litertlm / .litert models on GPU or CPU."
            }
        }
        if (vendorNpuReady) {
            return "LiteRT-LM $RUNTIME_VERSION ready (${hw.name} NPU + ${if (hasGpu) "GPU + " else ""}CPU)."
        }
        if (hw.detected) {
            return "LiteRT-LM $RUNTIME_VERSION ready (${if (hasGpu) "GPU + " else ""}CPU; ${hw.name} NPU falls back cleanly if unsupported)."
        }
        return "LiteRT-LM $RUNTIME_VERSION ready (${if (hasGpu) "GPU + " else ""}CPU)."
    }

    /**
     * Installs or repairs the pinned official Google Maven LiteRT-LM ARM64 native libraries
     * into `$HOME/litert_runtime/lib/` with strict SHA-256 verification.
     */
    @JvmStatic
    fun installRuntimeSync(ctx: Context, emitter: LocalLlmManager.EventEmitter?): Boolean {
        if (!INSTALLING.compareAndSet(false, true)) {
            emit(emitter, "litert_install_error", "LiteRT-LM runtime installation is already in progress.")
            return false
        }
        val tmpDir = File(getRuntimeDir(ctx), "tmp_${System.currentTimeMillis()}")
        try {
            val libDir = getLibDir(ctx)
            if (!libDir.exists() && !libDir.mkdirs()) {
                throw IOException("Cannot create LiteRT runtime directory: ${libDir.absolutePath}")
            }
            if (!tmpDir.exists() && !tmpDir.mkdirs()) {
                throw IOException("Cannot create temporary LiteRT download directory.")
            }

            emit(emitter, "litert_install_start", "Installing official Google LiteRT-LM $RUNTIME_VERSION + NPU runtimes...")

            var installedCount = 0
            for (artifact in PINNED_ARTIFACTS) {
                val allPresentAndValid = artifact.soEntries.all { so ->
                    val target = File(libDir, so.outputName)
                    target.isFile && sha256File(target).equals(so.sha256, ignoreCase = true)
                }
                if (allPresentAndValid) {
                    emit(emitter, "litert_install_log", "[OK] ${artifact.displayName} already verified.")
                    installedCount += artifact.soEntries.size
                    continue
                }

                emit(emitter, "litert_install_log", "Downloading ${artifact.displayName} from Google Maven...")
                val aarFile = File(tmpDir, "${artifact.id}.aar")
                try {
                    downloadPinnedArtifact(artifact.url, aarFile)
                    val actualAarHash = sha256File(aarFile)
                    if (!actualAarHash.equals(artifact.aarSha256, ignoreCase = true)) {
                        throw IOException(
                            "SHA-256 mismatch for ${artifact.id}: expected ${artifact.aarSha256.take(12)}, got ${actualAarHash.take(12)}"
                        )
                    }
                    val extracted = extractSoEntriesFromAar(aarFile, libDir, artifact.soEntries)
                    installedCount += extracted
                    emit(emitter, "litert_install_log", "[OK] Verified & extracted ${artifact.displayName} ($extracted lib(s)).")
                } catch (e: Exception) {
                    if (artifact.required) {
                        throw e
                    }
                    emit(
                        emitter,
                        "litert_install_log",
                        "[WARN] Optional ${artifact.displayName} skipped: ${e.message ?: e.javaClass.simpleName}"
                    )
                } finally {
                    aarFile.delete()
                }
            }

            if (!hasCoreLibraries(libDir)) {
                throw IOException("LiteRT-LM core libraries missing after installation.")
            }

            val done = JSONObject()
            done.put("type", "litert_install_done")
            done.put("ok", true)
            done.put("version", RUNTIME_VERSION)
            done.put("installedLibs", installedCount)
            done.put("libDir", libDir.absolutePath)
            emitter?.onEvent(done)
            return true
        } catch (e: Exception) {
            emit(emitter, "litert_install_error", e.message ?: "LiteRT-LM runtime installation failed")
            return false
        } finally {
            deleteRecursive(tmpDir)
            INSTALLING.set(false)
        }
    }

    /**
     * Safely extracts pinned `.so` entries from an `.aar` ZIP archive into [outDir],
     * verifying exact zip-entry paths (no zip-slip) and SHA-256 hashes before atomic move.
     */
    @JvmStatic
    @Throws(IOException::class)
    internal fun extractSoEntriesFromAar(
        aarFile: File,
        outDir: File,
        expectedEntries: List<SoSpec>
    ): Int {
        if (!outDir.exists() && !outDir.mkdirs()) {
            throw IOException("Cannot create output lib dir: ${outDir.absolutePath}")
        }
        val outDirCanon = outDir.canonicalFile
        val outDirCanonPrefix = outDirCanon.path.let { if (it.endsWith(File.separator)) it else it + File.separator }
        val maxSoEntryBytes = 256L * 1024L * 1024L
        val byPath = HashMap<String, SoSpec>(expectedEntries.size * 2)
        for (spec in expectedEntries) {
            byPath[spec.zipEntryPath] = spec
        }
        val extractedNames = HashSet<String>()
        ZipInputStream(FileInputStream(aarFile)).use { zis ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val entry = zis.nextEntry ?: break
                val entryName = entry.name ?: continue
                if (entry.isDirectory || entryName.contains("..") || entryName.contains("\\") || entryName.startsWith("/")) {
                    zis.closeEntry()
                    continue
                }
                val spec = byPath[entryName]
                if (spec == null) {
                    zis.closeEntry()
                    continue
                }
                val safeName = spec.outputName
                if (safeName.isEmpty() || safeName.contains("/") || safeName.contains("\\") || safeName.contains("..")) {
                    throw IOException("Unsafe library output name: $safeName")
                }
                val expectedSha = spec.sha256.trim()
                if (expectedSha.length != 64) {
                    throw IOException("Missing or invalid pinned SHA-256 for $safeName")
                }
                val target = File(outDirCanon, safeName)
                val targetCanon = target.canonicalFile
                if (!targetCanon.path.startsWith(outDirCanonPrefix)) {
                    throw IOException("Blocked zip-slip library target path: $safeName")
                }
                val tmpOut = File(outDirCanon, "$safeName.tmp.${System.nanoTime()}")
                val digest = MessageDigest.getInstance("SHA-256")
                try {
                    var totalBytes = 0L
                    FileOutputStream(tmpOut).use { fos ->
                        while (true) {
                            val n = zis.read(buf)
                            if (n == -1) break
                            totalBytes += n
                            if (totalBytes > maxSoEntryBytes) {
                                throw IOException("Extracted library $safeName exceeds size limit ($maxSoEntryBytes bytes)")
                            }
                            fos.write(buf, 0, n)
                            digest.update(buf, 0, n)
                        }
                        fos.flush()
                    }
                    val actualHash = bytesToHex(digest.digest())
                    if (!actualHash.equals(expectedSha, ignoreCase = true)) {
                        tmpOut.delete()
                        throw IOException(
                            "SHA-256 mismatch for $safeName: expected ${expectedSha.take(12)}, got ${actualHash.take(12)}"
                        )
                    }
                    applyMode0755(tmpOut)
                    var moved = false
                    try {
                        Os.rename(tmpOut.absolutePath, target.absolutePath)
                        if (!tmpOut.exists() && target.exists()) {
                            moved = true
                        }
                    } catch (_: Throwable) {
                    }
                    if (!moved && tmpOut.renameTo(target)) {
                        moved = true
                    }
                    if (!moved) {
                        if (target.exists()) {
                            target.delete()
                        }
                        if (!tmpOut.renameTo(target)) {
                            throw IOException("Failed to move verified library into place: $safeName")
                        }
                    }
                    applyMode0755(target)
                    extractedNames.add(safeName)
                } catch (e: Exception) {
                    tmpOut.delete()
                    throw e
                } finally {
                    zis.closeEntry()
                }
            }
        }
        for (spec in expectedEntries) {
            if (!extractedNames.contains(spec.outputName)) {
                throw IOException("Expected library ${spec.zipEntryPath} not found in AAR ${aarFile.name}")
            }
        }
        return extractedNames.size
    }

    @Throws(IOException::class)
    private fun downloadPinnedArtifact(initialUrl: String, targetFile: File) {
        var currentUrl = initialUrl
        var conn: HttpURLConnection? = null
        try {
            var code = -1
            for (hop in 0..MAX_REDIRECTS) {
                if (!isAllowedMavenUrl(currentUrl)) {
                    throw IOException("Blocked non-Google-Maven download URL: $currentUrl")
                }
                conn = URL(currentUrl).openConnection() as HttpURLConnection
                conn.instanceFollowRedirects = false
                conn.requestMethod = "GET"
                conn.connectTimeout = CONNECT_TIMEOUT_MS
                conn.readTimeout = READ_TIMEOUT_MS
                conn.setRequestProperty("User-Agent", "Paragrav-Android/2.0")
                code = conn.responseCode
                if (code == 301 || code == 302 || code == 303 || code == 307 || code == 308) {
                    val loc = conn.getHeaderField("Location")
                    conn.disconnect()
                    conn = null
                    if (hop == MAX_REDIRECTS || loc.isNullOrBlank()) {
                        throw IOException("Invalid or excessive redirects from Google Maven.")
                    }
                    currentUrl = URI.create(currentUrl).resolve(loc.trim()).toString()
                    continue
                }
                break
            }
            if (code !in 200..299) {
                throw IOException("Google Maven returned HTTP $code for ${targetFile.name}")
            }
            val activeConn = conn ?: throw IOException("Connection unavailable")
            activeConn.inputStream.use { input ->
                FileOutputStream(targetFile).use { fos ->
                    val buf = ByteArray(64 * 1024)
                    var total = 0L
                    while (true) {
                        val n = input.read(buf)
                        if (n == -1) break
                        total += n
                        if (total > MAX_AAR_BYTES) {
                            throw IOException("AAR exceeded safety size cap: ${targetFile.name}")
                        }
                        fos.write(buf, 0, n)
                    }
                    fos.flush()
                }
            }
        } finally {
            conn?.disconnect()
        }
    }

    @JvmStatic
    internal fun sha256File(file: File): String {
        val digest = MessageDigest.getInstance("SHA-256")
        FileInputStream(file).use { fis ->
            val buf = ByteArray(64 * 1024)
            while (true) {
                val n = fis.read(buf)
                if (n == -1) break
                digest.update(buf, 0, n)
            }
        }
        return bytesToHex(digest.digest())
    }

    private fun bytesToHex(bytes: ByteArray): String {
        val chars = "0123456789abcdef".toCharArray()
        val out = CharArray(bytes.size * 2)
        for (i in bytes.indices) {
            val v = bytes[i].toInt() and 0xFF
            out[i * 2] = chars[v ushr 4]
            out[i * 2 + 1] = chars[v and 0x0F]
        }
        return String(out)
    }

    private fun applyMode0755(file: File) {
        var applied = false
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            try {
                Os.chmod(file.absolutePath, MODE_0755)
                applied = true
            } catch (_: Throwable) {
            }
        }
        if (!applied) {
            try {
                file.setReadable(true, false)
                file.setExecutable(true, false)
                file.setWritable(true, true)
            } catch (_: Throwable) {
            }
        }
    }

    private fun deleteRecursive(f: File?) {
        if (f == null || !f.exists()) return
        if (f.isDirectory) {
            f.listFiles()?.forEach { deleteRecursive(it) }
        }
        f.delete()
    }

    private fun emit(emitter: LocalLlmManager.EventEmitter?, type: String, msg: String) {
        if (emitter == null) return
        try {
            val ev = JSONObject()
            ev.put("type", type)
            ev.put("message", msg)
            emitter.onEvent(ev)
        } catch (_: Exception) {
        }
    }
}
