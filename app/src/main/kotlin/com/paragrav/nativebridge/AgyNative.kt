package com.paragrav.nativebridge

/**
 * JNI bridge to libagy_native.so (Rust ARMv8.0-A native accelerators).
 * Every method has a safe Kotlin/JVM fallback if the native library is unavailable.
 *
 * IMPORTANT: Declared as a top-level `object` with `@JvmStatic external fun` so
 * `kotlinc` emits `public static final native` methods directly on
 * `com.paragrav.nativebridge.AgyNative`, matching the exact `Java_com_paragrav_nativebridge_AgyNative_*`
 * symbol names exported by `rust/libagy_native/src/lib.rs`.
 */
object AgyNative {

    private val loaded: Boolean = try {
        System.loadLibrary("agy_native")
        true
    } catch (_: Throwable) {
        false
    }

    @JvmStatic
    fun isAvailable(): Boolean = loaded

    @JvmStatic
    external fun nativeSha256File(path: String): String?

    @JvmStatic
    external fun nativeKillOrphanCores(myPid: Int): Boolean

    @JvmStatic
    external fun nativePrepareEnvTree(rootDir: String, targetPrefix: String): Int

    @JvmStatic
    external fun nativeSafeUrl(url: String?): String?

    @JvmStatic
    external fun nativeRedactLine(line: String?): String?

    @JvmStatic
    external fun nativeLogRedact(line: String?): String?

    @JvmStatic
    external fun nativeNormalizeRemoteUrl(raw: String?): String?

    @JvmStatic
    external fun nativeExtractInstanceId(raw: String?): String?

    /**
     * Permanent extensible Rust feature dispatcher. New pure-logic/crypto/protocol/fs
     * features live in rust/libagy_native/src/features/<name>.rs without adding new JNI glue.
     */
    @JvmStatic
    external fun nativeDispatch(feature: String, action: String, payloadJson: String): String?

    @JvmStatic
    external fun nativeVersion(): String?
}
