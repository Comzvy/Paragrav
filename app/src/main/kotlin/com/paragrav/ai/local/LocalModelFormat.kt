package com.paragrav.ai.local

import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.util.Locale
import java.util.regex.Pattern

/**
 * Format classification, filename validation, magic-header inspection, engine routing,
 * and NPU/platform target hint extraction for Local AI models (`.gguf`, `.litertlm`, `.litert`).
 */
enum class LocalModelFormat(
    @JvmField val id: String,
    @JvmField val extension: String,
    @JvmField val engine: String,
    @JvmField val displayLabel: String
) {
    GGUF("gguf", ".gguf", "llama.cpp", "GGUF"),
    LITERTLM("litertlm", ".litertlm", "litert-lm", "LiteRT-LM"),
    LITERT("litert", ".litert", "litert-lm", "LiteRT");

    data class ArtifactTargetHint(
        @JvmField val acceleratorHint: String, // npu | gpu | cpu | multi
        @JvmField val targetVendor: String,    // google | qualcomm | mediatek | any | non_android
        @JvmField val targetLabel: String,     // human-readable badge (e.g. "Google Tensor NPU", "NPU Ready", "GPU")
        @JvmField val androidCompatible: Boolean
    )

    val isLiteRt: Boolean
        get() = engine == ENGINE_LITERT_LM

    val isGguf: Boolean
        get() = this == GGUF

    companion object {
        const val ENGINE_LLAMA_CPP = "llama.cpp"
        const val ENGINE_LITERT_LM = "litert-lm"

        const val CONTAINER_GGUF = "gguf"
        const val CONTAINER_LITERTLM = "litertlm"
        const val CONTAINER_ZIP_TASK = "zip_task"
        const val CONTAINER_FLATBUFFER = "flatbuffer"
        const val CONTAINER_UNKNOWN = "unknown"

        private val SAFE_BASENAME_SEGMENT = Pattern.compile("^[A-Za-z0-9][A-Za-z0-9._-]{0,180}$")
        private val QUALCOMM_HINT = Regex("(?i)(?:^|[-_./])(qualcomm|qcom|qnn|hexagon|sm\\d{4}|qcs\\d{4}|sd\\d{3,4})(?:$|[-_./])")
        private val MEDIATEK_HINT = Regex("(?i)(?:^|[-_./])(mediatek|mtk|dimensity|mt\\d{4}[a-z0-9]*)(?:$|[-_./])")
        private val GOOGLE_TENSOR_HINT = Regex("(?i)(?:^|[-_./])(google[_-]?tensor|tensor[_-]?g\\d|gs\\d{3}|zuma|laguna)(?:$|[-_./])")
        private val NON_ANDROID_HINT = Regex("(?i)(?:^|[-_./])(coreai|apple|macos|ios|intel|lnl|ptl|nvidia|web)(?:$|[-_./])")
        private val GPU_HINT = Regex("(?i)(?:^|[-_./])gpu(?:$|[-_./])")

        @JvmStatic
        fun fromId(raw: String?): LocalModelFormat? {
            if (raw.isNullOrBlank()) return null
            return when (raw.trim().lowercase(Locale.US).removePrefix(".")) {
                "gguf" -> GGUF
                "litertlm", "litert-lm", "litert_lm" -> LITERTLM
                "litert" -> LITERT
                else -> null
            }
        }

        @JvmStatic
        fun fromFilename(filename: String?): LocalModelFormat? {
            if (filename.isNullOrBlank()) return null
            val lower = filename.trim().lowercase(Locale.US)
            return when {
                lower.endsWith(".litertlm") -> LITERTLM
                lower.endsWith(".litert") -> LITERT
                lower.endsWith(".gguf") -> GGUF
                else -> null
            }
        }

        @JvmStatic
        fun fromFileOrRecord(filename: String?, formatId: String?): LocalModelFormat {
            fromId(formatId)?.let { return it }
            fromFilename(filename)?.let { return it }
            return GGUF
        }

        @JvmStatic
        fun stripExtension(filename: String): String {
            val trimmed = filename.trim()
            val fmt = fromFilename(trimmed) ?: return trimmed
            return trimmed.substring(0, trimmed.length - fmt.extension.length)
        }

        /**
         * Validates a Hugging Face relative filename/path for any supported local model format
         * (`.gguf`, `.litertlm`, `.litert`). Permits up to 3 safe subdirectory segments
         * (e.g. `android/model.litertlm`) while strictly rejecting traversal, leading/trailing
         * slashes, backslashes, and control characters.
         */
        @JvmStatic
        fun isValidHfModelPath(rfilename: String?): Boolean {
            if (rfilename.isNullOrBlank()) return false
            val s = rfilename.trim()
            if (s.length > 240 || s.startsWith("/") || s.endsWith("/") ||
                s.contains("..") || s.contains("\\") || s.contains("//") || s.indexOf('\u0000') >= 0
            ) {
                return false
            }
            if (fromFilename(s) == null) {
                return false
            }
            val segments = s.split('/')
            if (segments.isEmpty() || segments.size > 4) {
                return false
            }
            for (seg in segments) {
                if (seg.isEmpty() || seg == "." || seg == ".." || !SAFE_BASENAME_SEGMENT.matcher(seg).matches()) {
                    return false
                }
            }
            return true
        }

        @JvmStatic
        fun isValidLiteRtFilename(filename: String?): Boolean {
            if (!isValidHfModelPath(filename)) return false
            val fmt = fromFilename(filename)
            return fmt == LITERTLM || fmt == LITERT
        }

        /**
         * Inspects the leading magic bytes of a file to identify its binary container kind:
         * - `"GGUF"` (4 bytes) -> [CONTAINER_GGUF]
         * - `"LITERTLM"` (8 bytes) -> [CONTAINER_LITERTLM]
         * - ZIP local header `PK\x03\x04` -> [CONTAINER_ZIP_TASK]
         * - FlatBuffer identifier `"TFL3"` or `"LTRT"` at bytes 4..7 -> [CONTAINER_FLATBUFFER]
         */
        @JvmStatic
        fun detectContainerMagic(file: File?): String {
            if (file == null || !file.isFile || file.length() < 4L) {
                return CONTAINER_UNKNOWN
            }
            val header = ByteArray(16)
            val readCount = try {
                FileInputStream(file).use { fis ->
                    var total = 0
                    while (total < header.size) {
                        val n = fis.read(header, total, header.size - total)
                        if (n < 0) break
                        total += n
                    }
                    total
                }
            } catch (_: IOException) {
                return CONTAINER_UNKNOWN
            }
            return detectContainerMagicBytes(header, readCount)
        }

        @JvmStatic
        fun detectContainerMagicBytes(header: ByteArray, length: Int = header.size): String {
            if (length >= 4 &&
                header[0] == 'G'.code.toByte() &&
                header[1] == 'G'.code.toByte() &&
                header[2] == 'U'.code.toByte() &&
                header[3] == 'F'.code.toByte()
            ) {
                return CONTAINER_GGUF
            }
            if (length >= 8 &&
                header[0] == 'L'.code.toByte() &&
                header[1] == 'I'.code.toByte() &&
                header[2] == 'T'.code.toByte() &&
                header[3] == 'E'.code.toByte() &&
                header[4] == 'R'.code.toByte() &&
                header[5] == 'T'.code.toByte() &&
                header[6] == 'L'.code.toByte() &&
                header[7] == 'M'.code.toByte()
            ) {
                return CONTAINER_LITERTLM
            }
            if (length >= 4 &&
                header[0] == 0x50.toByte() && // 'P'
                header[1] == 0x4B.toByte() && // 'K'
                header[2] == 0x03.toByte() &&
                header[3] == 0x04.toByte()
            ) {
                return CONTAINER_ZIP_TASK
            }
            if (length >= 8) {
                val id4 = String(header, 4, 4, Charsets.US_ASCII)
                if (id4 == "TFL3" || id4 == "LTRT") {
                    return CONTAINER_FLATBUFFER
                }
            }
            return CONTAINER_UNKNOWN
        }

        /**
         * Validates that [file] has a binary header compatible with [format].
         */
        @JvmStatic
        fun isValidModelHeader(file: File?, format: LocalModelFormat): Boolean {
            val magic = detectContainerMagic(file)
            return isMagicValidForFormat(magic, format)
        }

        @JvmStatic
        fun isMagicValidForFormat(magic: String, format: LocalModelFormat): Boolean {
            return when (format) {
                GGUF -> magic == CONTAINER_GGUF
                LITERTLM -> magic == CONTAINER_LITERTLM || magic == CONTAINER_ZIP_TASK
                LITERT -> magic == CONTAINER_LITERTLM || magic == CONTAINER_ZIP_TASK || magic == CONTAINER_FLATBUFFER
            }
        }

        /**
         * Parses hardware/NPU target metadata from Hugging Face `.litertlm` / `.litert` / `.gguf`
         * filenames (e.g. `gemma-4-E2B-it_Google_Tensor_G5.litertlm`,
         * `gemma-4-E2B-it_Qualcomm_QCS8275.litertlm`, `Qwen3-0.6B.mediatek.mt6993.litertlm`,
         * `gemma-4-E2B-it_NPU_Uncompiled.litertlm`, `gemma-4-E2B-it-gpu.litertlm`,
         * `gemma-4-E2B-it_coreai_4k.litertlm`).
         */
        @JvmStatic
        fun parseArtifactTargetHint(filename: String?, format: LocalModelFormat? = fromFilename(filename)): ArtifactTargetHint {
            val name = filename?.trim().orEmpty()
            val lower = name.lowercase(Locale.US)
            val effectiveFormat = format ?: GGUF
            if (effectiveFormat == GGUF) {
                return ArtifactTargetHint(
                    acceleratorHint = "multi",
                    targetVendor = "any",
                    targetLabel = "GGUF",
                    androidCompatible = true
                )
            }
            if (NON_ANDROID_HINT.containsMatchIn(lower)) {
                val label = when {
                    lower.contains("coreai") || lower.contains("apple") || lower.contains("macos") || lower.contains("ios") -> "Apple / CoreAI"
                    lower.contains("intel") || lower.contains("_lnl") || lower.contains("_ptl") -> "Intel NPU"
                    lower.contains("nvidia") -> "NVIDIA"
                    lower.contains("web") -> "WebGPU"
                    else -> "Desktop / Web"
                }
                return ArtifactTargetHint(
                    acceleratorHint = "cpu",
                    targetVendor = "non_android",
                    targetLabel = label,
                    androidCompatible = false
                )
            }
            if (GOOGLE_TENSOR_HINT.containsMatchIn(lower)) {
                val genMatch = Regex("(?i)tensor[_-]?g(\\d+)").find(name)
                val suffix = genMatch?.groupValues?.getOrNull(1)?.let { " G$it" } ?: ""
                return ArtifactTargetHint(
                    acceleratorHint = "npu",
                    targetVendor = "google",
                    targetLabel = "Google Tensor$suffix NPU",
                    androidCompatible = true
                )
            }
            if (QUALCOMM_HINT.containsMatchIn(lower)) {
                val socMatch = Regex("(?i)(sm\\d{4}|qcs\\d{4}|sd\\d{3,4})").find(name)
                val suffix = socMatch?.groupValues?.getOrNull(1)?.uppercase(Locale.US)?.let { " $it" } ?: ""
                return ArtifactTargetHint(
                    acceleratorHint = "npu",
                    targetVendor = "qualcomm",
                    targetLabel = "Qualcomm$suffix NPU",
                    androidCompatible = true
                )
            }
            if (MEDIATEK_HINT.containsMatchIn(lower)) {
                val socMatch = Regex("(?i)(mt\\d{4}[a-z0-9]*)").find(name)
                val suffix = socMatch?.groupValues?.getOrNull(1)?.uppercase(Locale.US)?.let { " $it" } ?: ""
                return ArtifactTargetHint(
                    acceleratorHint = "npu",
                    targetVendor = "mediatek",
                    targetLabel = "MediaTek$suffix NPU",
                    androidCompatible = true
                )
            }
            if (lower.contains("npu")) {
                return ArtifactTargetHint(
                    acceleratorHint = "npu",
                    targetVendor = "any",
                    targetLabel = if (lower.contains("uncompiled")) "NPU (JIT)" else "NPU Ready",
                    androidCompatible = true
                )
            }
            if (GPU_HINT.containsMatchIn(lower)) {
                return ArtifactTargetHint(
                    acceleratorHint = "gpu",
                    targetVendor = "any",
                    targetLabel = "LiteRT GPU",
                    androidCompatible = true
                )
            }
            return ArtifactTargetHint(
                acceleratorHint = "npu",
                targetVendor = "any",
                targetLabel = "NPU / GPU / CPU",
                androidCompatible = true
            )
        }
    }
}
