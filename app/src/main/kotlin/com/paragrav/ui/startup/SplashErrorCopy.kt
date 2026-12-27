package com.paragrav.ui.startup

import com.paragrav.ui.NativeCopy

/** Maps technical startup failures to plain language plus expandable detail. */
object SplashErrorCopy {

    data class Presentation(
        val title: String,
        val body: String,
        val nextStep: String,
        val technicalDetail: String,
    )

    @JvmStatic
    fun present(lang: String, technical: String?): Presentation {
        val detail = technical?.trim().orEmpty().ifEmpty {
            NativeCopy.text(lang, "splash_timeout_detail")
        }
        val mappedDetail = when {
            detail.contains("did not start within", ignoreCase = true) ->
                NativeCopy.text(lang, "splash_timeout_detail")
            detail.contains("renderer crashed", ignoreCase = true) ->
                NativeCopy.text(lang, "splash_renderer_detail")
            detail.contains("cannot start core service", ignoreCase = true) ->
                NativeCopy.text(lang, "splash_service_detail")
            else -> detail
        }
        return Presentation(
            title = NativeCopy.text(lang, "splash_failed_title"),
            body = NativeCopy.text(lang, "splash_failed_body"),
            nextStep = NativeCopy.text(lang, "splash_failed_next"),
            technicalDetail = if (mappedDetail == detail) detail else "$mappedDetail\n$detail",
        )
    }

    @JvmStatic
    fun phaseLabel(lang: String, phase: StartupProgress.Phase): String = when (phase) {
        StartupProgress.Phase.DOWNLOADING_CORE -> NativeCopy.text(lang, "splash_phase_download")
        StartupProgress.Phase.EXTRACTING_RUNTIME -> NativeCopy.text(lang, "splash_phase_runtime")
        StartupProgress.Phase.EXTRACTING_WEB -> NativeCopy.text(lang, "splash_phase_web")
        StartupProgress.Phase.STARTING_CORE -> NativeCopy.text(lang, "splash_phase_starting")
        StartupProgress.Phase.LOADING_UI -> NativeCopy.text(lang, "splash_phase_loading_ui")
        StartupProgress.Phase.RESTARTING -> NativeCopy.text(lang, "splash_phase_restarting")
        else -> NativeCopy.text(lang, "splash_preparing")
    }
}
