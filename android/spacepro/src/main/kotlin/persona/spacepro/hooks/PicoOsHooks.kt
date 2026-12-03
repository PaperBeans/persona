package persona.spacepro.hooks

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import com.pico.spatial.ui.platform.containers.openWindowContainer
import persona.spacepro.AGENT_WINDOW_ID
import persona.spacepro.REMOTE_SCREEN_WINDOW_ID
import persona.spacepro.VOICE_ORB_WINDOW_ID

/**
 * Safe, read-only and UI-navigation hooks bridging Persona with PICO OS 6 system intents,
 * system QR controls and spatial multi-window routing. [declaredFunctions] documents the intent actions; it is not
 * registered as an Android App Functions service yet (that needs compileSdk 36, a later phase of #21529).
 */
object PicoOsHooks {
    const val ACTION_OPEN_ASSISTANT = "persona.spacepro.ACTION_OPEN_ASSISTANT"
    const val ACTION_OPEN_AGENTS = "persona.spacepro.ACTION_OPEN_AGENTS"
    const val ACTION_REVIEW_NEEDS_YOU = "persona.spacepro.ACTION_REVIEW_NEEDS_YOU"
    const val ACTION_OPEN_AGENT_WINDOW = "persona.spacepro.ACTION_OPEN_AGENT_WINDOW"
    const val ACTION_OPEN_REMOTE_SCREEN = "persona.spacepro.ACTION_OPEN_REMOTE_SCREEN"
    const val ACTION_START_QR_PAIRING = "persona.spacepro.ACTION_START_QR_PAIRING"
    const val ACTION_ENTER_DEMO = "persona.spacepro.ACTION_ENTER_DEMO"

    const val EXTRA_MACHINE_ID = "machine_id"
    const val EXTRA_SESSION_ID = "session_id"

    private const val PICO_QR_PACKAGE = "com.picoxr.qrcode"

    data class AppFunctionSpec(
        val id: String,
        val action: String,
        val safetyTier: String,
    )

    /** Declared non-destructive App Functions exposed by Persona Space Pro. */
    val declaredFunctions: List<AppFunctionSpec> = listOf(
        AppFunctionSpec("persona.open_assistant", ACTION_OPEN_ASSISTANT, "navigation"),
        AppFunctionSpec("persona.open_agents", ACTION_OPEN_AGENTS, "navigation"),
        AppFunctionSpec("persona.review_needs_you", ACTION_REVIEW_NEEDS_YOU, "navigation"),
        AppFunctionSpec("persona.open_agent_window", ACTION_OPEN_AGENT_WINDOW, "navigation"),
        AppFunctionSpec("persona.open_remote_screen", ACTION_OPEN_REMOTE_SCREEN, "navigation"),
        AppFunctionSpec("persona.start_qr_pairing", ACTION_START_QR_PAIRING, "navigation"),
        AppFunctionSpec("persona.enter_demo", ACTION_ENTER_DEMO, "local_demo"),
    )

    sealed interface ResolvedIntentCommand {
        data object OpenAssistant : ResolvedIntentCommand
        data object OpenAgents : ResolvedIntentCommand
        data object ReviewNeedsYou : ResolvedIntentCommand
        data class OpenAgentWindow(val machineId: String?, val sessionId: String?) : ResolvedIntentCommand
        data class OpenRemoteScreen(val machineId: String?) : ResolvedIntentCommand
        data object StartQrPairing : ResolvedIntentCommand
        data object EnterDemo : ResolvedIntentCommand
        data class PairLink(val link: String) : ResolvedIntentCommand
    }

    fun resolveIntent(intent: Intent?): ResolvedIntentCommand? {
        if (intent == null) return null
        val dataUri: Uri? = intent.data
        if (dataUri != null && dataUri.scheme.equals("persona", ignoreCase = true)) {
            val full = dataUri.toString()
            return when (dataUri.host?.lowercase()) {
                "pair" -> ResolvedIntentCommand.PairLink(full)
                "agents" -> ResolvedIntentCommand.OpenAgents
                "needs-you" -> ResolvedIntentCommand.ReviewNeedsYou
                "demo" -> ResolvedIntentCommand.EnterDemo
                "screen" -> ResolvedIntentCommand.OpenRemoteScreen(dataUri.pathSegments.firstOrNull())
                else -> ResolvedIntentCommand.OpenAssistant
            }
        }
        return when (intent.action) {
            ACTION_OPEN_ASSISTANT -> ResolvedIntentCommand.OpenAssistant
            ACTION_OPEN_AGENTS -> ResolvedIntentCommand.OpenAgents
            ACTION_REVIEW_NEEDS_YOU -> ResolvedIntentCommand.ReviewNeedsYou
            ACTION_OPEN_AGENT_WINDOW -> ResolvedIntentCommand.OpenAgentWindow(
                machineId = intent.getStringExtra(EXTRA_MACHINE_ID),
                sessionId = intent.getStringExtra(EXTRA_SESSION_ID),
            )
            ACTION_OPEN_REMOTE_SCREEN -> ResolvedIntentCommand.OpenRemoteScreen(
                machineId = intent.getStringExtra(EXTRA_MACHINE_ID),
            )
            ACTION_START_QR_PAIRING -> ResolvedIntentCommand.StartQrPairing
            ACTION_ENTER_DEMO -> ResolvedIntentCommand.EnterDemo
            else -> null
        }
    }

    fun openDetachedAgentWindow(context: Context, machineId: String, sessionId: String) {
        val bundle = Bundle().apply {
            putString(EXTRA_MACHINE_ID, machineId)
            putString(EXTRA_SESSION_ID, sessionId)
        }
        try {
            context.openWindowContainer(
                id = AGENT_WINDOW_ID,
                tag = "${machineId}_$sessionId",
                bundle = bundle,
            )
        } catch (_: RuntimeException) {
            // Non-spatial Android preview environments do not host the PICO window container manager.
        }
    }

    fun openDetachedRemoteScreenWindow(context: Context, machineId: String) {
        val bundle = Bundle().apply {
            putString(EXTRA_MACHINE_ID, machineId)
        }
        try {
            context.openWindowContainer(
                id = REMOTE_SCREEN_WINDOW_ID,
                tag = "screen_$machineId",
                bundle = bundle,
            )
        } catch (_: RuntimeException) {
            // Non-spatial Android preview environments do not host the PICO window container manager.
        }
    }

    fun openVoiceOrbWindow(context: Context) {
        try {
            context.openWindowContainer(
                id = VOICE_ORB_WINDOW_ID,
                tag = "voice_orb",
            )
        } catch (_: RuntimeException) {
            // Non-spatial Android preview environments do not host the PICO window container manager.
        }
    }

    /** Safely invokes PICO OS 6's system QR launcher when installed; returns false on non-PICO hosts. */
    fun launchPicoSystemQrCenter(context: Context): Boolean {
        val launchIntent = context.packageManager.getLaunchIntentForPackage(PICO_QR_PACKAGE) ?: return false
        launchIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        return runCatching {
            context.startActivity(launchIntent)
            true
        }.getOrDefault(false)
    }
}
