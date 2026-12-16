package com.paragrav.net

import java.io.FileDescriptor
import java.lang.reflect.Method
import java.net.Socket

/**
 * Pure-JVM Linux TCP keepalive & user-timeout tuner shared by `CloudCodeHybridProxy`
 * and `LoopbackHttpProxy`.
 *
 * Deliberately free of `android.*` compile-time imports so JVM unit tests run
 * directly without the Android runtime while Android devices tune real kernel socket FDs
 * via `android.system.Os.setsockoptInt`.
 */
object TcpKeepAlive {

    /** Idle seconds before kernel sends first TCP keepalive probe (Android default is 7200s). */
    const val TCP_KEEPIDLE_SEC: Int = 30
    /** Seconds between unacknowledged TCP keepalive probes. */
    const val TCP_KEEPINTVL_SEC: Int = 10
    /** Unacknowledged TCP keepalive probes before failing a dead half-open peer (~60s total). */
    const val TCP_KEEPCNT_PROBES: Int = 3
    /** Linux TCP_USER_TIMEOUT in milliseconds (caps unacked retransmission/probe stall at 60s). */
    const val TCP_USER_TIMEOUT_MS: Int = 60_000

    const val MODE_ANDROID_OS: String = "android-os"
    const val MODE_JDK_EXTENDED: String = "jdk-extended"
    const val MODE_DEFAULT_ONLY: String = "default-only"

    // Linux ABI socket option constants (identical across arm64/arm/x86/x86_64).
    private const val LINUX_IPPROTO_TCP: Int = 6
    private const val LINUX_TCP_KEEPIDLE: Int = 4
    private const val LINUX_TCP_KEEPINTVL: Int = 5
    private const val LINUX_TCP_KEEPCNT: Int = 6
    private const val LINUX_TCP_USER_TIMEOUT: Int = 18

    /** Functional hook for setting integer socket options (unit-testable outside Android). */
    fun interface IntSockOptSetter {
        @Throws(Exception::class)
        fun set(level: Int, option: Int, value: Int)
    }

    private class AndroidOsHandles(
        val setsockoptInt: Method,
        val pfdFromSocket: Method?,
        val pfdGetFileDescriptor: Method?,
        val pfdClose: Method?,
        val socketGetFd: Method?
    )

    private class JdkExtendedHandles(
        val setOption: Method,
        val optIdle: Any?,
        val optIntvl: Any?,
        val optCnt: Any?
    )

    private val cachedAndroidSdkInt: Int by lazy(LazyThreadSafetyMode.PUBLICATION) {
        try {
            val buildVer = Class.forName("android.os.Build\$VERSION")
            buildVer.getField("SDK_INT").getInt(null)
        } catch (_: Throwable) {
            0
        }
    }

    private val androidOsHandles: AndroidOsHandles? by lazy(LazyThreadSafetyMode.PUBLICATION) {
        try {
            val osClass = Class.forName("android.system.Os")
            val setsockoptInt = osClass.getMethod(
                "setsockoptInt",
                FileDescriptor::class.java,
                Int::class.java,
                Int::class.java,
                Int::class.java
            )
            var pfdFromSocket: Method? = null
            var pfdGetFileDescriptor: Method? = null
            var pfdClose: Method? = null
            try {
                val pfdClass = Class.forName("android.os.ParcelFileDescriptor")
                pfdFromSocket = pfdClass.getMethod("fromSocket", Socket::class.java)
                pfdGetFileDescriptor = pfdClass.getMethod("getFileDescriptor")
                pfdClose = pfdClass.getMethod("close")
            } catch (_: Throwable) {
            }
            val socketGetFd = try {
                Socket::class.java.getMethod("getFileDescriptor\$")
            } catch (_: Throwable) {
                null
            }
            AndroidOsHandles(
                setsockoptInt = setsockoptInt,
                pfdFromSocket = pfdFromSocket,
                pfdGetFileDescriptor = pfdGetFileDescriptor,
                pfdClose = pfdClose,
                socketGetFd = socketGetFd
            )
        } catch (_: Throwable) {
            null
        }
    }

    private val jdkExtendedHandles: JdkExtendedHandles? by lazy(LazyThreadSafetyMode.PUBLICATION) {
        try {
            val eso = Class.forName("jdk.net.ExtendedSocketOptions")
            val sockOptClass = Class.forName("java.net.SocketOption")
            val setOption = Socket::class.java.getMethod("setOption", sockOptClass, Any::class.java)
            val optIdle = eso.getField("TCP_KEEPIDLE").get(null)
            val optIntvl = eso.getField("TCP_KEEPINTERVAL").get(null)
            val optCnt = eso.getField("TCP_KEEPCOUNT").get(null)
            JdkExtendedHandles(setOption, optIdle, optIntvl, optCnt)
        } catch (_: Throwable) {
            null
        }
    }

    /**
     * Applies Linux TCP keepalive & user-timeout options via the supplied `setsockoptInt`
     * callback: `TCP_KEEPIDLE=30s`, `TCP_KEEPINTVL=10s`, `TCP_KEEPCNT=3`,
     * and best-effort `TCP_USER_TIMEOUT=60000ms`.
     *
     * @return `true` if the three core keepalive options were applied successfully.
     */
    @JvmStatic
    fun applyLinuxOptions(setter: IntSockOptSetter?): Boolean {
        if (setter == null) {
            return false
        }
        try {
            setter.set(LINUX_IPPROTO_TCP, LINUX_TCP_KEEPIDLE, TCP_KEEPIDLE_SEC)
            setter.set(LINUX_IPPROTO_TCP, LINUX_TCP_KEEPINTVL, TCP_KEEPINTVL_SEC)
            setter.set(LINUX_IPPROTO_TCP, LINUX_TCP_KEEPCNT, TCP_KEEPCNT_PROBES)
        } catch (_: Throwable) {
            return false
        }
        try {
            setter.set(LINUX_IPPROTO_TCP, LINUX_TCP_USER_TIMEOUT, TCP_USER_TIMEOUT_MS)
        } catch (_: Throwable) {
            // Optional on restricted/older kernels; core keepalive probes are already active.
        }
        return true
    }

    /**
     * Enables `SO_KEEPALIVE` and tunes kernel keepalive intervals on `s`.
     *
     * @return `true` if kernel keepalive intervals were applied (Android Os or JDK options).
     */
    @JvmStatic
    fun configure(s: Socket?): Boolean {
        return MODE_DEFAULT_ONLY != configureWithMode(s)
    }

    /**
     * Enables `SO_KEEPALIVE` and tunes kernel keepalive intervals on `s`,
     * returning which tuning backend succeeded ([MODE_ANDROID_OS],
     * [MODE_JDK_EXTENDED], or [MODE_DEFAULT_ONLY]).
     */
    @JvmStatic
    fun configureWithMode(s: Socket?): String {
        if (s == null) {
            return MODE_DEFAULT_ONLY
        }
        try {
            s.keepAlive = true
        } catch (_: Exception) {
        }
        if (applyAndroidOsOptions(s)) {
            return MODE_ANDROID_OS
        }
        if (applyJdkExtendedOptions(s)) {
            return MODE_JDK_EXTENDED
        }
        return MODE_DEFAULT_ONLY
    }

    @JvmStatic
    fun getAndroidSdkInt(): Int = cachedAndroidSdkInt

    private fun applyAndroidOsOptions(s: Socket): Boolean {
        val sdk = getAndroidSdkInt()
        if (sdk <= 0) {
            return false
        }
        val handles = androidOsHandles ?: return false
        val setsockoptInt = handles.setsockoptInt

        // API 29+ (Android 10+): ParcelFileDescriptor.fromSocket() returns a dup() of the socket FD,
        // so closing it in finally safely closes only the duplicate while the live Socket stays open.
        if (sdk >= 29) {
            val fromSocket = handles.pfdFromSocket ?: return false
            val getFd = handles.pfdGetFileDescriptor ?: return false
            val closePfd = handles.pfdClose
            var pfd: Any? = null
            try {
                pfd = fromSocket.invoke(null, s)
                if (pfd != null) {
                    val fdObj = getFd.invoke(pfd)
                    if (fdObj is FileDescriptor && fdObj.valid()) {
                        return applyLinuxOptions { level, option, value ->
                            setsockoptInt.invoke(null, fdObj, level, option, value)
                        }
                    }
                }
            } catch (_: Throwable) {
            } finally {
                if (pfd != null && closePfd != null) {
                    try {
                        closePfd.invoke(pfd)
                    } catch (_: Throwable) {
                    }
                }
            }
            return false
        }

        // API 24-28: ParcelFileDescriptor.fromSocket() wraps the Socket's own FileDescriptor
        // without dup(), so closing it would close the live socket. Extract without taking ownership.
        try {
            val getFdMethod = handles.socketGetFd ?: s.javaClass.getMethod("getFileDescriptor\$")
            val fdObj = getFdMethod.invoke(s)
            if (fdObj is FileDescriptor && fdObj.valid()) {
                return applyLinuxOptions { level, option, value ->
                    setsockoptInt.invoke(null, fdObj, level, option, value)
                }
            }
        } catch (_: Throwable) {
        }
        return false
    }

    private fun applyJdkExtendedOptions(s: Socket): Boolean {
        val handles = jdkExtendedHandles ?: return false
        return try {
            handles.setOption.invoke(s, handles.optIdle, TCP_KEEPIDLE_SEC)
            handles.setOption.invoke(s, handles.optIntvl, TCP_KEEPINTVL_SEC)
            handles.setOption.invoke(s, handles.optCnt, TCP_KEEPCNT_PROBES)
            true
        } catch (_: Throwable) {
            false
        }
    }
}
