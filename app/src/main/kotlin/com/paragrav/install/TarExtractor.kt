package com.paragrav.install

import android.system.ErrnoException
import android.system.Os
import com.paragrav.util.FileModeUtil
import com.paragrav.util.PathSafety
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.nio.charset.StandardCharsets
import java.util.zip.GZIPInputStream

/** Pure-JVM tar fallback with path-checked regular files, directories and symlinks. */
object TarExtractor {

    @JvmStatic
    @Throws(IOException::class)
    fun untarGz(raw: InputStream, dest: File): Int {
        GZIPInputStream(BufferedInputStream(raw, 1 shl 16), 1 shl 16).use { input ->
            return untar(input, dest)
        }
    }

    /** @return number of symlinks materialized from the archive. */
    @JvmStatic
    @Throws(IOException::class)
    fun untar(input: InputStream, dest: File): Int {
        val header = ByteArray(512)
        val copyBuf = ByteArray(64 * 1024)
        val skipBuf = ByteArray(512)
        var pendingName: String? = null
        var pendingLink: String? = null
        var links = 0
        while (TarHeader.readBlock(input, header)) {
            if (TarHeader.isZeroBlock(header)) {
                break
            }
            var name: String? = TarHeader.readField(header, 0, 100)
            val mode = TarHeader.readOctal(header, 100, 8)
            val size = TarHeader.readOctal(header, 124, 12)
            var type = header[156].toInt() and 0xff
            var link = TarHeader.readField(header, 157, 100)
            val dirPrefix = TarHeader.readField(header, 345, 155)
            if (type == 0) {
                type = '0'.code
            }
            if (type == 'L'.code) {
                // Match Java String.trim() semantics (strips trailing NULs in GNU long names).
                pendingName = String(
                    readEntry(input, size, copyBuf, skipBuf),
                    StandardCharsets.UTF_8
                ).trim { it <= ' ' }
                continue
            }
            if (type == 'K'.code) {
                // GNU LongLink target (>100 bytes) for the following symlink entry.
                pendingLink = String(
                    readEntry(input, size, copyBuf, skipBuf),
                    StandardCharsets.UTF_8
                ).trim { it <= ' ' }
                continue
            }
            if (type == 'x'.code || type == 'g'.code) {
                skipEntry(input, size, skipBuf)
                continue
            }
            val hadLongName = pendingName != null
            if (pendingName != null) {
                name = pendingName
                pendingName = null
            } else if (dirPrefix.isNotEmpty()) {
                name = "$dirPrefix/$name"
            }
            if (pendingLink != null) {
                link = pendingLink
                pendingLink = null
            }
            @Suppress("UNUSED_VARIABLE")
            val ignoredHadLongName = hadLongName
            name = TarPath.normalize(name)
            if (name == null) {
                throw IOException("unsafe tar entry path")
            }
            if (name.isEmpty()) {
                skipEntry(input, size, skipBuf)
                continue
            }
            val out = File(dest, name)
            ensureParentInside(dest, out)

            when (type) {
                '5'.code -> {
                    skipEntry(input, size, skipBuf)
                    removeConflictingLeaf(out, true)
                    if (!out.isDirectory && !out.mkdirs() && !out.isDirectory) {
                        throw IOException("cannot create dir $out")
                    }
                    FileModeUtil.applyMode(out, mode)
                }
                '0'.code -> {
                    removeConflictingLeaf(out, false)
                    writeFile(input, out, size, dest, copyBuf, skipBuf)
                    FileModeUtil.applyMode(out, mode)
                }
                '2'.code -> {
                    skipEntry(input, size, skipBuf)
                    validateLinkTarget(dest, out, link)
                    removeConflictingLeaf(out, false)
                    try {
                        Os.symlink(link, out.absolutePath)
                    } catch (e: ErrnoException) {
                        throw IOException("cannot create symlink $out -> $link", e)
                    }
                    links++
                }
                else -> {
                    skipEntry(input, size, skipBuf)
                    throw IOException("unsupported tar entry type ${Char(type)} at $name")
                }
            }
        }
        return links
    }

    @Throws(IOException::class)
    private fun validateLinkTarget(dest: File, linkFile: File, target: String?) {
        if (target.isNullOrEmpty() || target.indexOf('\u0000') >= 0) {
            throw IOException("empty/invalid tar symlink target at $linkFile")
        }
        if (target.startsWith("/")) {
            val matcher = EnvPaths.TERMUX_ANY_PREFIX.matcher(target)
            if (!matcher.lookingAt()) {
                throw IOException("absolute tar symlink escapes env prefix: $target")
            }
            val suffix = target.substring(matcher.end())
            if (suffix.isNotEmpty()) {
                if (!suffix.startsWith("/")) {
                    throw IOException("absolute tar symlink escapes env prefix: $target")
                }
                val relSuffix = suffix.trimStart('/')
                if (relSuffix.isNotEmpty() && !PathSafety.isInside(dest, File(dest, relSuffix))) {
                    throw IOException("absolute tar symlink suffix escapes env prefix: $target")
                }
            }
            return
        }
        val resolved = File(linkFile.parentFile, target)
        if (!PathSafety.isInside(dest, resolved)) {
            throw IOException("tar symlink escapes env prefix: $linkFile -> $target")
        }
    }

    @Throws(IOException::class)
    private fun ensureParentInside(dest: File, out: File) {
        val parent = out.parentFile
        if (parent != null && !PathSafety.isInside(dest, parent)) {
            throw IOException("tar entry parent escapes env prefix: $out")
        }
        if (parent != null && !parent.isDirectory && !parent.mkdirs() && !parent.isDirectory) {
            throw IOException("cannot create parent $parent")
        }
    }

    @Throws(IOException::class)
    private fun removeConflictingLeaf(out: File, allowDirectory: Boolean) {
        if (TextFileDetector.isSymlink(out)) {
            try {
                Os.remove(out.absolutePath)
            } catch (e: ErrnoException) {
                throw IOException("cannot replace tar symlink $out", e)
            }
            return
        }
        if (!out.exists()) {
            return
        }
        if (out.isDirectory) {
            if (allowDirectory) {
                return
            }
            if (!out.delete()) {
                throw IOException("cannot replace non-empty tar directory $out")
            }
            return
        }
        if (!out.delete()) {
            throw IOException("cannot replace tar file $out")
        }
    }

    @Throws(IOException::class)
    private fun readEntry(
        input: InputStream,
        size: Long,
        copyBuf: ByteArray,
        skipBuf: ByteArray
    ): ByteArray {
        if (size < 0 || size > (8L shl 20)) {
            throw IOException("unreasonable tar entry size: $size")
        }
        val out = ByteArrayOutputStream(size.toInt())
        copy(input, out, size, copyBuf)
        skipPadding(input, size, skipBuf)
        return out.toByteArray()
    }

    @Throws(IOException::class)
    private fun skipEntry(input: InputStream, size: Long, skipBuf: ByteArray) {
        skipExactly(input, size, skipBuf)
        skipPadding(input, size, skipBuf)
    }

    @Throws(IOException::class)
    private fun writeFile(
        input: InputStream,
        out: File,
        size: Long,
        dest: File,
        copyBuf: ByteArray,
        skipBuf: ByteArray
    ) {
        ensureParentInside(dest, out)
        FileOutputStream(out).use { os ->
            copy(input, os, size, copyBuf)
        }
        skipPadding(input, size, skipBuf)
    }

    @Throws(IOException::class)
    private fun copy(input: InputStream, out: OutputStream, size: Long, buffer: ByteArray) {
        if (size < 0) {
            throw IOException("negative tar entry size: $size")
        }
        var remaining = size
        while (remaining > 0) {
            val toRead = minOf(buffer.size.toLong(), remaining).toInt()
            val read = input.read(buffer, 0, toRead)
            if (read < 0) {
                throw IOException("truncated tar entry")
            }
            out.write(buffer, 0, read)
            remaining -= read
        }
    }

    @Throws(IOException::class)
    private fun skipExactly(input: InputStream, size: Long, buffer: ByteArray) {
        if (size <= 0) {
            return
        }
        var remaining = size
        while (remaining > 0) {
            val toRead = minOf(buffer.size.toLong(), remaining).toInt()
            val read = input.read(buffer, 0, toRead)
            if (read < 0) {
                throw IOException("truncated tar entry")
            }
            remaining -= read
        }
    }

    @Throws(IOException::class)
    private fun skipPadding(input: InputStream, size: Long, skipBuf: ByteArray) {
        val pad = (512L - (size % 512L)) % 512L
        skipExactly(input, pad, skipBuf)
    }
}
