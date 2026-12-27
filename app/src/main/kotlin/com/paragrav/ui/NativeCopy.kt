package com.paragrav.ui

import android.content.Context
import java.util.Locale

/**
 * Indonesian and English copy for native startup screens. Android resources
 * are preferred when present; the tables below keep unit tests and first-frame
 * rendering working even if a resource lookup fails.
 */
object NativeCopy {

    const val LANG_EN = "en"
    const val LANG_ID = "id"

    @JvmStatic
    fun languageOf(context: Context?): String {
        val locale = try {
            val config = context?.resources?.configuration
            if (config != null) {
                @Suppress("DEPRECATION")
                if (android.os.Build.VERSION.SDK_INT >= 24) {
                    config.locales[0]
                } else {
                    config.locale
                }
            } else {
                Locale.getDefault()
            }
        } catch (_: Throwable) {
            Locale.getDefault()
        }
        return languageOf(locale)
    }

    @JvmStatic
    fun languageOf(locale: Locale?): String {
        val lang = locale?.language?.lowercase(Locale.US).orEmpty()
        return if (lang == "in" || lang == "id") LANG_ID else LANG_EN
    }

    @JvmStatic
    fun text(context: Context?, key: String): String {
        val lang = languageOf(context)
        val resId = resourceId(context, key)
        if (resId != 0 && context != null) {
            try {
                val fromRes = context.getString(resId)
                if (!fromRes.isNullOrEmpty()) {
                    return fromRes
                }
            } catch (_: Throwable) {
            }
        }
        return table(lang)[key] ?: EN[key] ?: key
    }

    @JvmStatic
    fun text(lang: String, key: String): String =
        table(lang)[key] ?: EN[key] ?: key

    internal fun table(lang: String): Map<String, String> =
        if (lang == LANG_ID) ID else EN

    internal fun keys(): Set<String> = EN.keys

    private fun resourceId(context: Context?, key: String): Int {
        if (context == null) return 0
        return try {
            context.resources.getIdentifier(key, "string", context.packageName)
        } catch (_: Throwable) {
            0
        }
    }

    internal val EN: Map<String, String> = linkedMapOf(
        "storage_title" to "File access",
        "storage_body" to "Paragrav needs All files access to open and edit projects in shared folders such as Documents. It also saves downloads, exported logs, and local model files there.",
        "storage_without" to "You can still chat without it. Opening and editing those projects, and saving files to shared folders, will wait until you allow access.",
        "storage_continue" to "Continue",
        "storage_later" to "Not now",
        "storage_continue_a11y" to "Continue and open All files access settings",
        "storage_later_a11y" to "Not now. Continue without file access",
        "storage_denied_title" to "File access is still off",
        "storage_denied_body" to "Projects in shared folders cannot be opened or edited until you allow All files access. Downloads and saving to those folders will also wait. You can continue and turn it on later.",
        "storage_retry" to "Try again",
        "storage_retry_a11y" to "Try again and open All files access settings",
        "storage_skip" to "Continue without access",
        "storage_skip_a11y" to "Continue without file access",
        "storage_legacy_title" to "Storage access",
        "storage_legacy_body" to "Paragrav needs storage access to open and edit projects in shared folders such as Documents. It also saves downloads, exported logs, and local model files there.",
        "storage_download_blocked" to "Download paused. Allow file access to save it.",
        "storage_download_denied" to "Download cancelled because file access is off.",
        "splash_preparing" to "Preparing Paragrav…",
        "splash_preparing_a11y" to "Preparing Paragrav",
        "splash_longer" to "This is taking longer than usual",
        "splash_phase_runtime" to "Unpacking the core",
        "splash_phase_web" to "Unpacking the app screens",
        "splash_phase_starting" to "Starting the core",
        "splash_phase_loading_ui" to "Loading the workspace",
        "splash_phase_download" to "Downloading the core",
        "splash_phase_restarting" to "Restarting Paragrav",
        "splash_progress_a11y" to "Preparation progress",
        "splash_failed_title" to "Paragrav could not start",
        "splash_failed_body" to "Try again, or restart the phone.",
        "splash_failed_next" to "Tap Retry to start again.",
        "splash_retry" to "Retry",
        "splash_retry_a11y" to "Retry starting Paragrav",
        "splash_switch_engine" to "Switch to Antigravity",
        "splash_switch_engine_a11y" to "Switch to the Antigravity engine and retry",
        "splash_details_show" to "Details",
        "splash_details_hide" to "Hide details",
        "splash_details_show_a11y" to "Show technical details",
        "splash_details_hide_a11y" to "Hide technical details",
        "splash_copy_logs" to "Copy logs",
        "splash_copy_logs_a11y" to "Copy diagnostic logs",
        "splash_save_logs" to "Save logs",
        "splash_save_logs_a11y" to "Save and share diagnostic logs",
        "splash_restarting_title" to "Restarting Paragrav",
        "splash_restarting_body" to "The core stopped and is starting again.",
        "splash_timeout_detail" to "Startup took too long without making progress.",
        "splash_renderer_detail" to "The app screen stopped repeatedly.",
        "splash_service_detail" to "The core service could not start.",
    )

    internal val ID: Map<String, String> = linkedMapOf(
        "storage_title" to "Akses file",
        "storage_body" to "Paragrav memerlukan Akses semua file untuk membuka dan mengedit proyek di folder bersama seperti Documents. Akses itu juga dipakai untuk menyimpan unduhan, log yang diekspor, dan file model lokal.",
        "storage_without" to "Anda tetap bisa mengobrol tanpa izin ini. Membuka dan mengedit proyek itu, serta menyimpan file ke folder bersama, menunggu sampai akses diizinkan.",
        "storage_continue" to "Lanjut",
        "storage_later" to "Nanti saja",
        "storage_continue_a11y" to "Lanjut dan buka setelan Akses semua file",
        "storage_later_a11y" to "Nanti saja. Lanjutkan tanpa akses file",
        "storage_denied_title" to "Akses file masih nonaktif",
        "storage_denied_body" to "Proyek di folder bersama tidak bisa dibuka atau diedit sampai Akses semua file diizinkan. Unduhan dan penyimpanan ke folder itu juga menunggu. Anda bisa lanjut dan mengaktifkannya nanti.",
        "storage_retry" to "Coba lagi",
        "storage_retry_a11y" to "Coba lagi dan buka setelan Akses semua file",
        "storage_skip" to "Lanjut tanpa akses",
        "storage_skip_a11y" to "Lanjutkan tanpa akses file",
        "storage_legacy_title" to "Akses penyimpanan",
        "storage_legacy_body" to "Paragrav memerlukan akses penyimpanan untuk membuka dan mengedit proyek di folder bersama seperti Documents. Akses itu juga dipakai untuk menyimpan unduhan, log yang diekspor, dan file model lokal.",
        "storage_download_blocked" to "Unduhan ditunda. Izinkan akses file untuk menyimpannya.",
        "storage_download_denied" to "Unduhan dibatalkan karena akses file nonaktif.",
        "splash_preparing" to "Menyiapkan Paragrav…",
        "splash_preparing_a11y" to "Menyiapkan Paragrav",
        "splash_longer" to "Ini lebih lama dari biasanya",
        "splash_phase_runtime" to "Membongkar inti",
        "splash_phase_web" to "Membongkar tampilan aplikasi",
        "splash_phase_starting" to "Menyalakan inti",
        "splash_phase_loading_ui" to "Memuat ruang kerja",
        "splash_phase_download" to "Mengunduh inti",
        "splash_phase_restarting" to "Menyalakan ulang Paragrav",
        "splash_progress_a11y" to "Progres persiapan",
        "splash_failed_title" to "Paragrav belum bisa dimulai",
        "splash_failed_body" to "Coba lagi, atau mulai ulang HP.",
        "splash_failed_next" to "Ketuk Coba lagi untuk memulai ulang.",
        "splash_retry" to "Coba lagi",
        "splash_retry_a11y" to "Coba lagi menyalakan Paragrav",
        "splash_switch_engine" to "Beralih ke Antigravity",
        "splash_switch_engine_a11y" to "Beralih ke mesin Antigravity lalu coba lagi",
        "splash_details_show" to "Detail",
        "splash_details_hide" to "Sembunyikan detail",
        "splash_details_show_a11y" to "Tampilkan detail teknis",
        "splash_details_hide_a11y" to "Sembunyikan detail teknis",
        "splash_copy_logs" to "Salin log",
        "splash_copy_logs_a11y" to "Salin log diagnostik",
        "splash_save_logs" to "Simpan log",
        "splash_save_logs_a11y" to "Simpan dan bagikan log diagnostik",
        "splash_restarting_title" to "Menyalakan ulang Paragrav",
        "splash_restarting_body" to "Inti berhenti dan sedang dinyalakan lagi.",
        "splash_timeout_detail" to "Penyiapan terlalu lama tanpa kemajuan.",
        "splash_renderer_detail" to "Layar aplikasi berhenti berulang kali.",
        "splash_service_detail" to "Layanan inti tidak bisa dimulai.",
    )
}
