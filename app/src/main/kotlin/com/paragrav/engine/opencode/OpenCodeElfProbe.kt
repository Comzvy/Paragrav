package com.paragrav.engine.opencode

import java.io.File
import java.io.InputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder

/**
 * Pure-JVM ELF64/AArch64 header probe used to determine how to launch an imported
 * or downloaded OpenCode binary on Android:
 *  - [ElfKind.BIONIC]: Android Bionic binary (`PT_INTERP = /system/bin/linker64`)
 *  - [ElfKind.STATIC]: static Linux ELF64 binary (no `PT_INTERP`)
 *  - [ElfKind.GLIBC]: glibc dynamic binary (launch through Paragrav's glibc loader + `liblse_compat.so`)
 *  - [ElfKind.MUSL]: musl dynamic binary (incompatible with Paragrav's bundled glibc loader)
 *  - [ElfKind.INVALID]: non-ELF64, non-ARM64, or malformed header
 */
object OpenCodeElfProbe {

    enum class ElfKind {
        BIONIC,
        STATIC,
        GLIBC,
        MUSL,
        INVALID
    }

    data class ProbeResult(
        val kind: ElfKind,
        val interp: String = "",
        val minLoadAlign: Long = 0L,
        val error: String = ""
    )

    private const val ELF_MAGIC_0 = 0x7f
    private const val ELF_MAGIC_1 = 'E'.code
    private const val ELF_MAGIC_2 = 'L'.code
    private const val ELF_MAGIC_3 = 'F'.code
    private const val ELFCLASS64 = 2
    private const val ELFDATA2LSB = 1
    private const val ET_EXEC = 2
    private const val ET_DYN = 3
    private const val EM_AARCH64 = 183
    private const val PT_LOAD = 1
    private const val PT_INTERP = 3
    private const val MAX_PROBE_BYTES = 65536

    @JvmStatic
    fun probeFile(file: File?): ProbeResult {
        if (file == null || !file.isFile) {
            return ProbeResult(ElfKind.INVALID, error = "File does not exist")
        }
        return try {
            file.inputStream().use { fis -> probe(fis) }
        } catch (t: Throwable) {
            ProbeResult(ElfKind.INVALID, error = "Failed to read ELF header: ${t.message}")
        }
    }

    @JvmStatic
    fun probe(input: InputStream?): ProbeResult {
        if (input == null) return ProbeResult(ElfKind.INVALID, error = "Null stream")
        val buf = ByteArray(MAX_PROBE_BYTES)
        var total = 0
        while (total < MAX_PROBE_BYTES) {
            val n = input.read(buf, total, MAX_PROBE_BYTES - total)
            if (n <= 0) break
            total += n
        }
        return probeBytes(buf, total)
    }

    @JvmStatic
    fun probeBytes(data: ByteArray?, len: Int = data?.size ?: 0): ProbeResult {
        if (data == null || len < 64) {
            return ProbeResult(ElfKind.INVALID, error = "File too small for ELF64 header")
        }
        if (data[0].toInt() and 0xFF != ELF_MAGIC_0 ||
            data[1].toInt() and 0xFF != ELF_MAGIC_1 ||
            data[2].toInt() and 0xFF != ELF_MAGIC_2 ||
            data[3].toInt() and 0xFF != ELF_MAGIC_3
        ) {
            return ProbeResult(ElfKind.INVALID, error = "Not an ELF binary")
        }
        if (data[4].toInt() and 0xFF != ELFCLASS64) {
            return ProbeResult(ElfKind.INVALID, error = "Not a 64-bit ELF binary")
        }
        if (data[5].toInt() and 0xFF != ELFDATA2LSB) {
            return ProbeResult(ElfKind.INVALID, error = "Not a little-endian ELF binary")
        }
        val bb = ByteBuffer.wrap(data, 0, len).order(ByteOrder.LITTLE_ENDIAN)
        val eType = bb.getShort(16).toInt() and 0xFFFF
        val eMachine = bb.getShort(18).toInt() and 0xFFFF
        if (eType != ET_EXEC && eType != ET_DYN) {
            return ProbeResult(ElfKind.INVALID, error = "Unsupported ELF type: $eType")
        }
        if (eMachine != EM_AARCH64) {
            return ProbeResult(ElfKind.INVALID, error = "Not ARM64/AArch64 (e_machine=$eMachine)")
        }
        val ePhoff = bb.getLong(32)
        val ePhentsize = bb.getShort(54).toInt() and 0xFFFF
        val ePhnum = bb.getShort(56).toInt() and 0xFFFF
        if (ePhoff < 0L || ePhentsize < 56 || ePhnum <= 0 || ePhoff + ePhentsize.toLong() * ePhnum > len.toLong()) {
            return ProbeResult(ElfKind.INVALID, error = "Invalid ELF program header table")
        }

        var interp = ""
        var minAlign = Long.MAX_VALUE
        for (i in 0 until ePhnum) {
            val off = (ePhoff + ePhentsize.toLong() * i).toInt()
            val pType = bb.getInt(off)
            val pOffset = bb.getLong(off + 8)
            val pFilesz = bb.getLong(off + 32)
            val pAlign = bb.getLong(off + 48)
            if (pType == PT_LOAD && pAlign > 0L) {
                if (pAlign < minAlign) minAlign = pAlign
            } else if (pType == PT_INTERP && pFilesz in 1L..4096L && pOffset >= 0L && pOffset + pFilesz <= len.toLong()) {
                val raw = data.copyOfRange(pOffset.toInt(), (pOffset + pFilesz).toInt())
                val nul = raw.indexOf(0.toByte())
                val end = if (nul >= 0) nul else raw.size
                interp = String(raw, 0, end, Charsets.UTF_8).trim()
            }
        }
        if (minAlign == Long.MAX_VALUE) minAlign = 0L

        val kind = when {
            interp.isEmpty() -> ElfKind.STATIC
            interp.contains("linker64") || interp.startsWith("/system/") -> ElfKind.BIONIC
            interp.contains("musl", ignoreCase = true) -> ElfKind.MUSL
            else -> ElfKind.GLIBC
        }
        return ProbeResult(kind, interp, minAlign, "")
    }
}
