package com.paragrav.engine.opencode

import org.junit.Test
import java.nio.ByteBuffer
import java.nio.ByteOrder

class OpenCodeElfProbeTest {

    private var passed = 0
    private fun assertTrue(label: String, cond: Boolean) {
        if (!cond) throw AssertionError("$label: expected true")
        passed++
    }
    private fun assertEq(label: String, expected: Any?, actual: Any?) {
        if (expected != actual) throw AssertionError("$label: expected <$expected> got <$actual>")
        passed++
    }

    private fun buildElf(interp: String?): ByteArray {
        val interpBytes = interp?.let { (it + "\u0000").toByteArray(Charsets.UTF_8) } ?: ByteArray(0)
        val phoff = 64
        val phentsize = 56
        val phnum = if (interpBytes.isNotEmpty()) 3 else 2
        val interpOffset = phoff + phentsize * phnum
        val total = interpOffset + interpBytes.size + 64
        val buf = ByteArray(total)
        val bb = ByteBuffer.wrap(buf).order(ByteOrder.LITTLE_ENDIAN)
        buf[0] = 0x7f; buf[1] = 'E'.code.toByte(); buf[2] = 'L'.code.toByte(); buf[3] = 'F'.code.toByte()
        buf[4] = 2; buf[5] = 1
        bb.putShort(16, 3) // ET_DYN
        bb.putShort(18, 183) // EM_AARCH64
        bb.putLong(32, phoff.toLong())
        bb.putShort(54, phentsize.toShort())
        bb.putShort(56, phnum.toShort())
        // PT_LOAD
        bb.putInt(phoff, 1)
        bb.putLong(phoff + 48, 0x4000L)
        if (interpBytes.isNotEmpty()) {
            val off2 = phoff + phentsize
            bb.putInt(off2, 3) // PT_INTERP
            bb.putLong(off2 + 8, interpOffset.toLong())
            bb.putLong(off2 + 32, interpBytes.size.toLong())
            System.arraycopy(interpBytes, 0, buf, interpOffset, interpBytes.size)
        }
        return buf
    }

    @Test
    fun runSuite() {
        passed = 0
        val bionic = OpenCodeElfProbe.probeBytes(buildElf("/system/bin/linker64"))
        assertEq("bionic kind", OpenCodeElfProbe.ElfKind.BIONIC, bionic.kind)
        assertEq("bionic align", 0x4000L, bionic.minLoadAlign)

        val glibc = OpenCodeElfProbe.probeBytes(buildElf("/lib/ld-linux-aarch64.so.1"))
        assertEq("glibc kind", OpenCodeElfProbe.ElfKind.GLIBC, glibc.kind)

        val stat = OpenCodeElfProbe.probeBytes(buildElf(null))
        assertEq("static kind", OpenCodeElfProbe.ElfKind.STATIC, stat.kind)

        val bad = OpenCodeElfProbe.probeBytes("not-an-elf-binary-here".toByteArray() + ByteArray(64))
        assertEq("invalid kind", OpenCodeElfProbe.ElfKind.INVALID, bad.kind)
        assertTrue("invalid error non-empty", bad.error.isNotEmpty())

        // Wrong architecture
        val wrongArch = buildElf("/system/bin/linker64")
        ByteBuffer.wrap(wrongArch).order(ByteOrder.LITTLE_ENDIAN).putShort(18, 62)
        assertEq("x86_64 rejected", OpenCodeElfProbe.ElfKind.INVALID, OpenCodeElfProbe.probeBytes(wrongArch).kind)

        println("OpenCodeElfProbeTest: ALL $passed ASSERTIONS PASSED")
    }

    companion object {
        @JvmStatic fun main(args: Array<String>) { OpenCodeElfProbeTest().runSuite() }
    }
}
