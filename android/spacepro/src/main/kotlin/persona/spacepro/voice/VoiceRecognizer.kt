package persona.spacepro.voice

import android.content.Context
import android.content.Intent
import android.os.Bundle
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer

/**
 * The headset's platform speech service behind the voice orb. Must be used on the main thread. Reports everything as
 * [VoiceOrbEvent]s; holds no state of its own beyond the running recognizer.
 */
class VoiceRecognizer(
    private val context: Context,
    private val onEvent: (VoiceOrbEvent) -> Unit,
) {
    private var recognizer: SpeechRecognizer? = null

    fun start(languageTag: String) {
        stop()
        if (!SpeechRecognizer.isRecognitionAvailable(context)) {
            onEvent(VoiceOrbEvent.RecognizerUnavailable)
            return
        }
        val speech = runCatching { SpeechRecognizer.createSpeechRecognizer(context) }.getOrNull()
        if (speech == null) {
            onEvent(VoiceOrbEvent.RecognizerUnavailable)
            return
        }
        recognizer = speech
        speech.setRecognitionListener(Listener(speech))
        val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
            .putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
            .putExtra(RecognizerIntent.EXTRA_LANGUAGE, languageTag)
            .putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true)
        runCatching { speech.startListening(intent) }.onFailure {
            stop()
            onEvent(VoiceOrbEvent.RecognizerUnavailable)
        }
    }

    fun stop() {
        val speech = recognizer ?: return
        recognizer = null
        try {
            speech.cancel()
            speech.destroy()
        } catch (_: RuntimeException) {
            // The speech service may already be gone; nothing is left to release.
        }
    }

    private inner class Listener(private val speech: SpeechRecognizer) : RecognitionListener {
        private fun current() = recognizer === speech

        override fun onReadyForSpeech(params: Bundle?) {
            if (current()) onEvent(VoiceOrbEvent.Ready)
        }

        override fun onPartialResults(partialResults: Bundle?) {
            if (!current()) return
            val text = partialResults?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull().orEmpty()
            if (text.isNotBlank()) onEvent(VoiceOrbEvent.Partial(text))
        }

        override fun onResults(results: Bundle?) {
            if (!current()) return
            val text = results?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)?.firstOrNull().orEmpty()
            stop()
            onEvent(VoiceOrbEvent.Final(text))
        }

        override fun onError(error: Int) {
            if (!current()) return
            stop()
            onEvent(
                when (error) {
                    SpeechRecognizer.ERROR_INSUFFICIENT_PERMISSIONS -> VoiceOrbEvent.PermissionDenied
                    // The service has no model for this language: retrying will not help.
                    SpeechRecognizer.ERROR_LANGUAGE_NOT_SUPPORTED,
                    SpeechRecognizer.ERROR_LANGUAGE_UNAVAILABLE,
                    -> VoiceOrbEvent.RecognizerUnavailable
                    else -> VoiceOrbEvent.Failed(error)
                },
            )
        }

        override fun onBeginningOfSpeech() = Unit
        override fun onRmsChanged(rmsdB: Float) = Unit
        override fun onBufferReceived(buffer: ByteArray?) = Unit
        override fun onEndOfSpeech() = Unit
        override fun onEvent(eventType: Int, params: Bundle?) = Unit
    }
}
