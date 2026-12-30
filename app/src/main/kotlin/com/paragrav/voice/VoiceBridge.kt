package com.paragrav.voice

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import android.speech.tts.TextToSpeech
import android.speech.tts.UtteranceProgressListener
import android.util.Log
import com.paragrav.bridge.AndroidBridge
import com.paragrav.ui.MainActivity
import org.json.JSONObject
import java.util.Locale
import java.util.concurrent.atomic.AtomicLong

/**
 * Native Android Voice-to-Text (SpeechRecognizer + RecognizerIntent fallback)
 * and Text-to-Speech (TTS) bridge for the Paragrav WebView UI.
 */
object VoiceBridge {

    private const val TAG = "VoiceBridge"

    @Volatile
    private var mainHandler: Handler? = null

    private var speechRecognizer: SpeechRecognizer? = null
    private var activeSessionId: String? = null
    private var activeContinuous: Boolean = false
    private var activeLang: String? = null
    private var isListening: Boolean = false
    private var stopRequested: Boolean = false
    private var hasReceivedAnySpeech: Boolean = false
    private var usingActivityDialog: Boolean = false
    private val accumulatedTranscript = StringBuilder()
    private var lastPartialSegment: String = ""
    private var pendingRestartRunnable: Runnable? = null
    private var pendingStopTimeoutRunnable: Runnable? = null
    private var consecutiveSilentErrorRestarts: Int = 0

    private var ttsEngine: TextToSpeech? = null
    private var ttsReady: Boolean = false
    private var ttsGeneration: Int = 0
    private var pendingTtsText: String? = null
    private var pendingTtsLang: String? = null
    private val ttsUtteranceSeq = AtomicLong(0L)

    @Volatile
    private var activeTtsUtteranceId: String? = null

    internal interface VoiceLeaseCallbacks {
        fun onSttEnded(activity: MainActivity?)
        fun onTtsEnded()
    }

    @Volatile
    private var leaseCallbacks: VoiceLeaseCallbacks? = object : VoiceLeaseCallbacks {
        override fun onSttEnded(activity: MainActivity?) {
            try {
                if (activity != null) {
                    activity.setVoiceSttActive(false)
                } else {
                    MainActivity.onVoiceSttEnded()
                }
            } catch (_: Throwable) {
            }
        }

        override fun onTtsEnded() {
            try {
                MainActivity.onVoiceTtsEnded()
            } catch (_: Throwable) {
            }
        }
    }

    private fun notifySttEnded(activity: MainActivity?) {
        val cb = leaseCallbacks
        if (cb != null) {
            try {
                cb.onSttEnded(activity)
            } catch (_: Throwable) {
            }
        }
    }

    private fun notifyTtsEnded() {
        val cb = leaseCallbacks
        if (cb != null) {
            try {
                cb.onTtsEnded()
            } catch (_: Throwable) {
            }
        }
    }

    private fun mainHandler(): Handler {
        mainHandler?.let { return it }
        synchronized(VoiceBridge::class.java) {
            mainHandler?.let { return it }
            val created = Handler(Looper.getMainLooper())
            mainHandler = created
            return created
        }
    }

    @JvmStatic
    fun isRecognitionAvailable(context: Context?): Boolean {
        if (context == null) {
            return false
        }
        try {
            if (SpeechRecognizer.isRecognitionAvailable(context)) {
                return true
            }
        } catch (_: Throwable) {
        }
        return try {
            val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
            intent.resolveActivity(context.packageManager) != null
        } catch (_: Throwable) {
            false
        }
    }

    @JvmStatic
    fun startListening(
        activity: MainActivity?,
        sessionId: String?,
        continuous: Boolean,
        lang: String?
    ) {
        if (activity == null) {
            return
        }
        mainHandler().post(Runnable {
            activity.ensureRecordAudioPermission(
                Runnable {
                    startListeningInternal(activity, sessionId, continuous, lang)
                },
                Runnable {
                    notifySttEnded(activity)
                    emitEvent(
                        activity,
                        sessionId,
                        "error",
                        null,
                        "Microphone permission (RECORD_AUDIO) denied. Please enable microphone access in App Settings."
                    )
                }
            )
        })
    }

    private fun startListeningInternal(
        activity: MainActivity,
        sessionId: String?,
        continuous: Boolean,
        lang: String?
    ) {
        if (activity.isFinishing || activity.isDestroyed) {
            notifySttEnded(activity)
            return
        }
        destroyRecognizerInternal()

        activeSessionId = sessionId
        activeContinuous = continuous
        activeLang = lang
        isListening = true
        stopRequested = false
        hasReceivedAnySpeech = false
        usingActivityDialog = false
        consecutiveSilentErrorRestarts = 0
        accumulatedTranscript.setLength(0)
        lastPartialSegment = ""

        var serviceAvailable = false
        try {
            serviceAvailable = SpeechRecognizer.isRecognitionAvailable(activity)
        } catch (t: Throwable) {
            Log.w(TAG, "isRecognitionAvailable check failed: ${t.message}")
        }

        if (!serviceAvailable) {
            Log.i(TAG, "SpeechRecognizer service not directly available; trying RecognizerIntent activity")
            if (launchRecognizerActivity(activity, sessionId, lang)) {
                return
            }
            resetSessionState()
            notifySttEnded(activity)
            emitEvent(
                activity,
                sessionId,
                "fallback_webaudio",
                null,
                "Native SpeechRecognizer service unavailable"
            )
            return
        }

        try {
            val recognizer = SpeechRecognizer.createSpeechRecognizer(activity.applicationContext)
            speechRecognizer = recognizer
            recognizer.setRecognitionListener(object : RecognitionListener {
                override fun onReadyForSpeech(params: Bundle?) {
                    emitEvent(activity, sessionId, "ready", null, null)
                }

                override fun onBeginningOfSpeech() {
                    hasReceivedAnySpeech = true
                    consecutiveSilentErrorRestarts = 0
                }

                override fun onRmsChanged(rmsdB: Float) {
                }

                override fun onBufferReceived(buffer: ByteArray?) {
                }

                override fun onEndOfSpeech() {
                }

                override fun onError(error: Int) {
                    if (activeSessionId != sessionId) {
                        return
                    }
                    Log.w(TAG, "SpeechRecognizer onError: $error (stopRequested=$stopRequested)")

                    // Silence / timeout while user still has mic open: seamlessly restart listening
                    if (error == SpeechRecognizer.ERROR_NO_MATCH ||
                        error == SpeechRecognizer.ERROR_SPEECH_TIMEOUT
                    ) {
                        if (isListening && !stopRequested) {
                            consecutiveSilentErrorRestarts++
                            restartSegmentListening(activity, sessionId)
                            return
                        }
                        finishSessionSuccess(activity, sessionId)
                        return
                    }

                    // If stop was already requested, finalize whatever transcript we have
                    if (stopRequested || accumulatedTranscript.length > 0 || lastPartialSegment.isNotEmpty()) {
                        finishSessionSuccess(activity, sessionId)
                        return
                    }

                    // If SpeechRecognizer failed before any speech was captured (e.g. OEM restriction),
                    // try launching the system voice recognition dialog or fallback to WebAudio
                    destroyRecognizerInternal()
                    if (!usingActivityDialog && launchRecognizerActivity(activity, sessionId, activeLang)) {
                        return
                    }
                    resetSessionState()
                    notifySttEnded(activity)
                    emitEvent(
                        activity,
                        sessionId,
                        "fallback_webaudio",
                        null,
                        mapErrorMessage(error)
                    )
                }

                override fun onResults(results: Bundle?) {
                    if (activeSessionId != sessionId) {
                        return
                    }
                    var segment = extractBestMatch(results)
                    if (segment.isEmpty()) {
                        segment = lastPartialSegment
                    }
                    lastPartialSegment = ""

                    if (segment.isNotEmpty()) {
                        hasReceivedAnySpeech = true
                        consecutiveSilentErrorRestarts = 0
                        if (activeContinuous) {
                            emitEvent(activity, sessionId, "final_segment", segment.trim(), null)
                        } else {
                            appendSegment(segment)
                            emitEvent(activity, sessionId, "partial", accumulatedTranscript.toString(), null)
                        }
                    }

                    if (isListening && !stopRequested) {
                        restartSegmentListening(activity, sessionId)
                    } else {
                        finishSessionSuccess(activity, sessionId)
                    }
                }

                override fun onPartialResults(partialResults: Bundle?) {
                    if (activeSessionId != sessionId) {
                        return
                    }
                    val partial = extractBestMatch(partialResults)
                    if (partial.isEmpty()) {
                        return
                    }
                    hasReceivedAnySpeech = true
                    consecutiveSilentErrorRestarts = 0
                    lastPartialSegment = partial
                    val combined = buildCombinedPreview(partial)
                    emitEvent(activity, sessionId, "partial", combined, null)
                }

                override fun onEvent(eventType: Int, params: Bundle?) {
                }
            })

            emitEvent(activity, sessionId, "ready", null, null)
            recognizer.startListening(buildRecognizerIntent(activity, lang))
        } catch (t: Throwable) {
            Log.e(TAG, "Failed to start SpeechRecognizer: ${t.message}", t)
            destroyRecognizerInternal()
            if (launchRecognizerActivity(activity, sessionId, lang)) {
                return
            }
            resetSessionState()
            notifySttEnded(activity)
            emitEvent(activity, sessionId, "fallback_webaudio", null, t.message)
        }
    }

    internal fun computeSilentRestartDelayMs(consecutiveErrors: Int): Long = when {
        consecutiveErrors <= 1 -> 80L
        consecutiveErrors == 2 -> 200L
        consecutiveErrors == 3 -> 400L
        else -> 800L
    }

    private fun restartSegmentListening(activity: MainActivity, sessionId: String?) {
        clearPendingRestartCallback()
        val delayMs = computeSilentRestartDelayMs(consecutiveSilentErrorRestarts)
        val task = object : Runnable {
            override fun run() {
                if (pendingRestartRunnable === this) {
                    pendingRestartRunnable = null
                }
                if (!isListening || stopRequested || activeSessionId != sessionId) {
                    return
                }
                if (activity.isFinishing || activity.isDestroyed) {
                    finishSessionSuccess(activity, sessionId)
                    return
                }
                try {
                    val recognizer = speechRecognizer
                    if (recognizer != null) {
                        recognizer.cancel()
                        recognizer.startListening(buildRecognizerIntent(activity, activeLang))
                    }
                } catch (t: Throwable) {
                    Log.w(TAG, "Failed to restart segment listening: ${t.message}")
                    finishSessionSuccess(activity, sessionId)
                }
            }
        }
        pendingRestartRunnable = task
        mainHandler().postDelayed(task, delayMs)
    }

    @JvmStatic
    fun stopListening(activity: MainActivity?, sessionId: String?) {
        mainHandler().post(Runnable {
            val currentSession = activeSessionId
            if (currentSession == null) {
                notifySttEnded(activity)
                return@Runnable
            }
            if (!sessionId.isNullOrEmpty() && sessionId != currentSession) {
                return@Runnable
            }
            val targetSession = currentSession
            stopRequested = true
            isListening = false
            clearPendingRestartCallback()
            if (usingActivityDialog) {
                return@Runnable
            }
            val recognizer = speechRecognizer
            if (recognizer != null) {
                try {
                    recognizer.stopListening()
                } catch (_: Throwable) {
                }
                // Safety timeout in case onResults is not called after stopListening()
                clearPendingStopTimeoutCallback()
                val timeoutTask = object : Runnable {
                    override fun run() {
                        if (pendingStopTimeoutRunnable === this) {
                            pendingStopTimeoutRunnable = null
                        }
                        if (activeSessionId == targetSession) {
                            finishSessionSuccess(activity, targetSession)
                        }
                    }
                }
                pendingStopTimeoutRunnable = timeoutTask
                mainHandler().postDelayed(timeoutTask, 600L)
            } else {
                finishSessionSuccess(activity, targetSession)
            }
        })
    }

    @JvmStatic
    fun cancelListening(activity: MainActivity?, sessionId: String?) {
        mainHandler().post(Runnable {
            val currentSession = activeSessionId
            if (!sessionId.isNullOrEmpty() && currentSession != null && sessionId != currentSession) {
                return@Runnable
            }
            clearPendingCallbacks()
            resetSessionState()
            destroyRecognizerInternal()
            notifySttEnded(activity)
        })
    }

    @JvmStatic
    fun onActivityRecognitionResult(activity: MainActivity?, resultCode: Int, data: Intent?) {
        val sessionId = activeSessionId
        if (sessionId.isNullOrEmpty()) {
            return
        }
        usingActivityDialog = false
        isListening = false
        stopRequested = true
        if (resultCode == Activity.RESULT_OK && data != null) {
            val matches = data.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)
            if (!matches.isNullOrEmpty() && !matches[0].isNullOrEmpty()) {
                appendSegment(matches[0])
            }
        }
        finishSessionSuccess(activity, sessionId)
    }

    private fun launchRecognizerActivity(
        activity: MainActivity,
        sessionId: String?,
        lang: String?
    ): Boolean {
        if (activity.isFinishing || activity.isDestroyed) {
            return false
        }
        try {
            val intent = buildRecognizerIntent(activity, lang)
            intent.putExtra(RecognizerIntent.EXTRA_PROMPT, "Speak now...")
            if (intent.resolveActivity(activity.packageManager) != null) {
                usingActivityDialog = true
                emitEvent(activity, sessionId, "ready", null, null)
                MainActivity.suppressNextLauncherIconSwitch()
                @Suppress("DEPRECATION")
                activity.startActivityForResult(intent, MainActivity.REQUEST_VOICE_RECOGNITION)
                return true
            }
        } catch (t: Throwable) {
            Log.w(TAG, "launchRecognizerActivity failed: ${t.message}")
        }
        return false
    }

    private fun finishSessionSuccess(activity: MainActivity?, sessionId: String?) {
        if (activeSessionId != sessionId) {
            return
        }
        if (lastPartialSegment.isNotEmpty()) {
            if (activeContinuous) {
                emitEvent(activity, sessionId, "final_segment", lastPartialSegment.trim(), null)
            } else {
                appendSegment(lastPartialSegment)
            }
            lastPartialSegment = ""
        }
        val finalText = accumulatedTranscript.toString().trim()
        if (!activeContinuous && finalText.isNotEmpty()) {
            emitEvent(activity, sessionId, "final", finalText, null)
        }
        emitEvent(activity, sessionId, "complete", finalText, null)
        clearPendingCallbacks()
        resetSessionState()
        destroyRecognizerInternal()
        notifySttEnded(activity)
    }

    private fun clearPendingRestartCallback() {
        val h = mainHandler
        val pending = pendingRestartRunnable
        if (pending != null) {
            h?.removeCallbacks(pending)
            pendingRestartRunnable = null
        }
    }

    private fun clearPendingStopTimeoutCallback() {
        val h = mainHandler
        val pending = pendingStopTimeoutRunnable
        if (pending != null) {
            h?.removeCallbacks(pending)
            pendingStopTimeoutRunnable = null
        }
    }

    private fun clearPendingCallbacks() {
        clearPendingRestartCallback()
        clearPendingStopTimeoutCallback()
    }

    private fun resetSessionState() {
        activeSessionId = null
        activeContinuous = false
        activeLang = null
        isListening = false
        stopRequested = false
        hasReceivedAnySpeech = false
        usingActivityDialog = false
        consecutiveSilentErrorRestarts = 0
        accumulatedTranscript.setLength(0)
        lastPartialSegment = ""
    }

    @JvmStatic
    internal fun releaseQuietly(first: Runnable?, second: Runnable?) {
        if (first != null) {
            try {
                first.run()
            } catch (_: Throwable) {
            }
        }
        if (second != null) {
            try {
                second.run()
            } catch (_: Throwable) {
            }
        }
    }

    private fun destroyRecognizerInternal() {
        val recognizer = speechRecognizer
        speechRecognizer = null
        if (recognizer != null) {
            releaseQuietly(
                Runnable { recognizer.cancel() },
                Runnable { recognizer.destroy() }
            )
        }
    }

    private fun buildRecognizerIntent(context: Context, lang: String?): Intent {
        val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
        intent.putExtra(
            RecognizerIntent.EXTRA_LANGUAGE_MODEL,
            RecognizerIntent.LANGUAGE_MODEL_FREE_FORM
        )
        intent.putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true)
        intent.putExtra(RecognizerIntent.EXTRA_MAX_RESULTS, 3)
        intent.putExtra(RecognizerIntent.EXTRA_CALLING_PACKAGE, context.packageName)
        if (!lang.isNullOrEmpty() && !"auto".equals(lang, ignoreCase = true)) {
            intent.putExtra(RecognizerIntent.EXTRA_LANGUAGE, lang)
            intent.putExtra(RecognizerIntent.EXTRA_LANGUAGE_PREFERENCE, lang)
        }
        return intent
    }

    private fun extractBestMatch(bundle: Bundle?): String {
        if (bundle == null) {
            return ""
        }
        val matches = bundle.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)
        if (!matches.isNullOrEmpty()) {
            for (m in matches) {
                if (m != null && m.trim().isNotEmpty()) {
                    return m.trim()
                }
            }
        }
        return ""
    }

    @JvmStatic
    internal fun appendSegment(segment: String?) {
        if (segment.isNullOrEmpty()) {
            return
        }
        val trimmed = segment.trim()
        if (trimmed.isEmpty()) {
            return
        }
        if (accumulatedTranscript.length > 0 &&
            accumulatedTranscript[accumulatedTranscript.length - 1] != ' '
        ) {
            accumulatedTranscript.append(' ')
        }
        accumulatedTranscript.append(trimmed)
    }

    @JvmStatic
    internal fun buildCombinedPreview(partial: String?): String {
        if (accumulatedTranscript.length == 0) {
            return partial?.trim() ?: ""
        }
        if (partial.isNullOrEmpty()) {
            return accumulatedTranscript.toString()
        }
        return "$accumulatedTranscript ${partial.trim()}"
    }

    private fun mapErrorMessage(error: Int): String {
        return when (error) {
            SpeechRecognizer.ERROR_AUDIO -> "Failed to record audio from microphone"
            SpeechRecognizer.ERROR_CLIENT -> "Client speech recognition service unavailable"
            SpeechRecognizer.ERROR_INSUFFICIENT_PERMISSIONS -> "Microphone permission not granted"
            SpeechRecognizer.ERROR_NETWORK,
            SpeechRecognizer.ERROR_NETWORK_TIMEOUT -> "Network error during voice recognition"
            SpeechRecognizer.ERROR_NO_MATCH,
            SpeechRecognizer.ERROR_SPEECH_TIMEOUT -> "No speech detected"
            SpeechRecognizer.ERROR_RECOGNIZER_BUSY -> "Voice recognition service is busy"
            SpeechRecognizer.ERROR_SERVER -> "Voice recognition server error"
            else -> "Voice recognition failed (code $error)"
        }
    }

    private fun emitEvent(
        activity: MainActivity?,
        sessionId: String?,
        type: String?,
        text: String?,
        error: String?
    ) {
        if (activity == null) {
            return
        }
        mainHandler().post(Runnable {
            if (activity.isFinishing || activity.isDestroyed) return@Runnable
            val wv = activity.getWebView() ?: return@Runnable
            try {
                val ev = JSONObject()
                ev.put("sessionId", sessionId ?: "")
                ev.put("type", type ?: "")
                if (text != null) {
                    ev.put("text", text)
                }
                if (error != null) {
                    ev.put("error", error)
                }
                val safeJson = AndroidBridge.escapeJsonForEvaluateJavascript(ev.toString())
                val js = "window.__onAgVoiceEvent && window.__onAgVoiceEvent($safeJson);"
                wv.evaluateJavascript(js, null)
            } catch (t: Throwable) {
                Log.w(TAG, "emitEvent failed: ${t.message}")
            }
        })
    }

    /** Speaks text aloud using Android's native TextToSpeech engine. */
    @JvmStatic
    fun speakText(context: Context?, text: String?, lang: String?) {
        if (context == null || text.isNullOrEmpty()) {
            notifyTtsEnded()
            return
        }
        mainHandler().post(Runnable {
            if (ttsEngine == null) {
                pendingTtsText = text
                pendingTtsLang = lang
                val gen = ++ttsGeneration
                val created = arrayOfNulls<TextToSpeech>(1)
                try {
                    val engine = TextToSpeech(context.applicationContext) { status ->
                        mainHandler().post(Runnable {
                            onTtsInitResult(gen, status, created[0])
                        })
                    }
                    created[0] = engine
                    installUtteranceProgressListener(engine)
                    ttsEngine = engine
                } catch (t: Throwable) {
                    Log.w(TAG, "TextToSpeech init threw: ${t.message}")
                    shutdownTtsInternal()
                }
            } else if (ttsReady) {
                speakTextInternal(text, lang)
            } else {
                pendingTtsText = text
                pendingTtsLang = lang
            }
        })
    }

    private fun installUtteranceProgressListener(engine: TextToSpeech?) {
        if (engine == null) {
            return
        }
        try {
            engine.setOnUtteranceProgressListener(object : UtteranceProgressListener() {
                override fun onStart(utteranceId: String?) {
                }

                override fun onDone(utteranceId: String?) {
                    onTtsUtteranceFinished(utteranceId)
                }

                @Deprecated("Deprecated in Java")
                @Suppress("OVERRIDE_DEPRECATION")
                override fun onError(utteranceId: String?) {
                    onTtsUtteranceFinished(utteranceId)
                }

                override fun onError(utteranceId: String?, errorCode: Int) {
                    onTtsUtteranceFinished(utteranceId)
                }

                override fun onStop(utteranceId: String?, interrupted: Boolean) {
                    onTtsUtteranceFinished(utteranceId)
                }
            })
        } catch (t: Throwable) {
            Log.w(TAG, "installUtteranceProgressListener failed: ${t.message}")
        }
    }

    @JvmStatic
    internal fun onTtsUtteranceFinished(utteranceId: String?): Boolean {
        val current = activeTtsUtteranceId
        if (current == null || current != utteranceId) {
            return false
        }
        activeTtsUtteranceId = null
        notifyTtsEnded()
        return true
    }

    @JvmStatic
    internal fun onTtsInitResult(gen: Int, status: Int, createdEngine: TextToSpeech?): Boolean {
        if (gen != ttsGeneration || (createdEngine != null && createdEngine !== ttsEngine)) {
            if (createdEngine != null && createdEngine !== ttsEngine) {
                shutdownTtsEngine(createdEngine)
            }
            return false
        }
        if (status == TextToSpeech.SUCCESS) {
            ttsReady = true
            val t = pendingTtsText
            if (t != null) {
                val l = pendingTtsLang
                pendingTtsText = null
                pendingTtsLang = null
                speakTextInternal(t, l)
            }
            return true
        }
        shutdownTtsInternal()
        return false
    }

    private fun speakTextInternal(text: String, lang: String?) {
        val engine = ttsEngine
        if (engine == null || !ttsReady) {
            activeTtsUtteranceId = null
            notifyTtsEnded()
            return
        }
        val utteranceId = "agy-tts-${ttsUtteranceSeq.incrementAndGet()}"
        activeTtsUtteranceId = utteranceId
        try {
            if (!lang.isNullOrEmpty()) {
                val loc = Locale.forLanguageTag(lang)
                engine.setLanguage(loc)
            } else {
                engine.setLanguage(Locale.getDefault())
            }
            val res = engine.speak(text, TextToSpeech.QUEUE_FLUSH, null, utteranceId)
            if (res != TextToSpeech.SUCCESS) {
                onTtsUtteranceFinished(utteranceId)
            }
        } catch (t: Throwable) {
            Log.w(TAG, "speakTextInternal failed: ${t.message}")
            onTtsUtteranceFinished(utteranceId)
        }
    }

    @JvmStatic
    fun stopSpeaking() {
        activeTtsUtteranceId = null
        notifyTtsEnded()
        mainHandler().post(Runnable {
            pendingTtsText = null
            pendingTtsLang = null
            val engine = ttsEngine
            if (engine != null) {
                try {
                    engine.stop()
                } catch (_: Throwable) {
                }
            }
        })
    }

    /**
     * Releases any active [SpeechRecognizer] and [TextToSpeech] instances
     * and clears pending voice callbacks. Null-safe and idempotent.
     */
    @JvmStatic
    fun shutdown() {
        val main = Looper.getMainLooper()
        if (main == null || Looper.myLooper() == main) {
            shutdownInternal()
        } else {
            mainHandler().post(Runnable {
                shutdownInternal()
            })
        }
    }

    @JvmStatic
    internal fun shutdownInternal() {
        clearPendingCallbacks()
        resetSessionState()
        destroyRecognizerInternal()
        shutdownTtsInternal()
        notifySttEnded(null)
    }

    private fun shutdownTtsInternal() {
        ttsGeneration++
        ttsReady = false
        pendingTtsText = null
        pendingTtsLang = null
        activeTtsUtteranceId = null
        val engine = ttsEngine
        ttsEngine = null
        if (engine != null) {
            shutdownTtsEngine(engine)
        }
        notifyTtsEnded()
    }

    private fun shutdownTtsEngine(engine: TextToSpeech) {
        releaseQuietly(
            Runnable { engine.stop() },
            Runnable { engine.shutdown() }
        )
    }

    @JvmStatic
    internal fun getTtsGenerationForTest(): Int = ttsGeneration

    @JvmStatic
    internal fun isTtsReadyForTest(): Boolean = ttsReady

    @JvmStatic
    internal fun seedPendingTtsForTest(text: String?, lang: String?) {
        ttsGeneration++
        ttsReady = false
        pendingTtsText = text
        pendingTtsLang = lang
    }

    @JvmStatic
    internal fun seedActiveUtteranceForTest(utteranceId: String?) {
        activeTtsUtteranceId = utteranceId
    }

    @JvmStatic
    internal fun setLeaseCallbacksForTest(cb: VoiceLeaseCallbacks?): VoiceLeaseCallbacks? {
        val prev = leaseCallbacks
        leaseCallbacks = cb
        return prev
    }
}
