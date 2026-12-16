package com.paragrav.util

import java.io.File
import java.io.IOException
import java.lang.reflect.Array as ReflectArray
import java.lang.reflect.Method

/** Canonical-path containment checks. */
object PathSafety {

    private val isWindowsHost: Boolean = File.separatorChar == '\\'

    private class NioRealPathHandles(
        val toPath: Method,
        val toRealPath: Method,
        val emptyLinkOptions: Any
    )

    private val nioRealPathHandles: NioRealPathHandles? by lazy {
        try {
            val pathClass = Class.forName("java.nio.file.Path")
            val linkOptionClass = Class.forName("java.nio.file.LinkOption")
            val emptyOptions = ReflectArray.newInstance(linkOptionClass, 0)
            val toPath = File::class.java.getMethod("toPath")
            val toRealPath = pathClass.getMethod("toRealPath", emptyOptions.javaClass)
            NioRealPathHandles(toPath, toRealPath, emptyOptions)
        } catch (_: Throwable) {
            null
        }
    }

    /**
     * Resolves the canonical path while following symbolic links on both POSIX (Android/Linux/macOS,
     * where `File.canonicalPath` calls `realpath(3)`) and Windows JVM hosts (where `File.canonicalPath`
     * does not follow NTFS symlinks, so `Path.toRealPath()` is invoked via reflection on the deepest
     * existing ancestor to preserve Android API 24 compatibility).
     */
    @JvmStatic
    @Throws(IOException::class)
    fun canonicalPath(file: File): String {
        if (!isWindowsHost) {
            return file.canonicalPath
        }
        val canon = file.canonicalFile
        val handles = nioRealPathHandles ?: return canon.path
        val missingSegments = ArrayList<String>()
        var cur: File? = canon
        while (cur != null) {
            try {
                val p = handles.toPath.invoke(cur)
                val real = handles.toRealPath.invoke(p, handles.emptyLinkOptions)
                if (real != null) {
                    var resolved = File(real.toString())
                    for (i in missingSegments.size - 1 downTo 0) {
                        resolved = File(resolved, missingSegments[i])
                    }
                    return resolved.path
                }
            } catch (_: Throwable) {
                val name = cur.name
                val parent = cur.parentFile ?: break
                if (name.isNotEmpty()) {
                    missingSegments.add(name)
                }
                cur = parent
            }
        }
        return canon.path
    }

    @JvmStatic
    @Throws(IOException::class)
    fun canonicalFile(file: File): File = File(canonicalPath(file))

    @JvmStatic
    @Throws(IOException::class)
    fun isInside(root: File, file: File): Boolean {
        val rootPath = canonicalPath(root)
        val filePath = canonicalPath(file)
        return filePath == rootPath
            || (filePath.length > rootPath.length
                && filePath[rootPath.length] == File.separatorChar
                && filePath.startsWith(rootPath))
    }
}
