package persona.spacepro.state

import persona.core.contracts.AgentState
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.parseTime
import persona.spacepro.voice.VoiceOrbState

/** Super Rule 3: Assistant and Agents are the only primary home destinations. */
enum class PrimaryDestination {
    Assistant,
    Agents,
}

enum class SettingsSection {
    Connection,
    Language,
    SpatialHooks,
    About,
}

enum class AgentQuickFilter {
    All,
    NeedsYou,
    Working,
}

enum class SubwindowTab {
    Terminal,
    Chat,
    Approvals,
}

sealed interface SubwindowMode {
    data object None : SubwindowMode
    data class AgentInspector(val sessionKey: SessionKey, val tab: SubwindowTab = SubwindowTab.Terminal) : SubwindowMode
    data class NeedsYouReviewer(val interactionId: String? = null) : SubwindowMode
    data object PicoHooks : SubwindowMode
}

sealed interface WorkspaceMode {
    data object Unpaired : WorkspaceMode
    data object Demo : WorkspaceMode
    data class Live(
        val hubAddress: String,
        val hubId: String,
        val connectionState: ConnectionState,
    ) : WorkspaceMode
}

enum class OptimisticStatus {
    Processing,
    Held,
    Delivered,
    Failed,
}

data class OptimisticMessage(
    val clientMessageId: String,
    val text: String,
    val status: OptimisticStatus,
    val error: String? = null,
)

data class RemoteScreenTarget(
    val machineId: String,
    val machineName: String,
    val hubUrl: String? = null,
    val bearerToken: String? = null,
    val hubFingerprint: String? = null,
    val systemTrusted: Boolean = false,
    val demoMode: Boolean = false,
    val viewOnly: Boolean = true,
)

data class TerminalSnapshot(
    val cols: Int = TerminalGeometry.DEFAULT_COLS,
    val rows: Int = TerminalGeometry.DEFAULT_ROWS,
    val lines: List<String> = emptyList(),
    val isLive: Boolean = false,
)

sealed interface PairingStatus {
    data object Idle : PairingStatus
    data class Connecting(val stageLabel: String) : PairingStatus
    data class Failed(val message: String) : PairingStatus
}

/**
 * Transcript projection enforcing Super Rule 2:
 * consecutive tool_use / tool_result / thinking / fold items collapse by default into a single expandable summary line.
 */
sealed interface TranscriptRow {
    val stableId: String

    data class MessageRow(
        override val stableId: String,
        val isUser: Boolean,
        val text: String,
        val timestamp: String?,
        val optimisticStatus: OptimisticStatus? = null,
    ) : TranscriptRow

    data class ToolGroupRow(
        override val stableId: String,
        val steps: List<ToolStepSummary>,
    ) : TranscriptRow
}

data class ToolStepSummary(
    val id: String,
    val name: String,
    val detail: String,
    val isError: Boolean = false,
)

data class SpatialUiState(
    val workspaceMode: WorkspaceMode = WorkspaceMode.Unpaired,
    val primaryDestination: PrimaryDestination = PrimaryDestination.Assistant,
    val settingsOpen: Boolean = false,
    val settingsSection: SettingsSection = SettingsSection.Connection,
    val machines: List<Machine> = emptyList(),
    val sessions: List<Session> = emptyList(),
    val mainAssistantSessionId: String? = null,
    val selectedAssistantSessionKey: SessionKey? = null,
    val selectedAgentSessionKey: SessionKey? = null,
    val selectedMachineFilterId: String? = null,
    val agentFilter: AgentQuickFilter = AgentQuickFilter.All,
    val itemsBySession: Map<SessionKey, List<Item>> = emptyMap(),
    val pendingInteractions: List<Interaction> = emptyList(),
    val reviewedPlanIds: Set<String> = emptySet(),
    val subwindowMode: SubwindowMode = SubwindowMode.None,
    val poppedAgentWindowKey: SessionKey? = null,
    val remoteScreenTargets: Map<String, RemoteScreenTarget> = emptyMap(),
    /** Recorded when the workspace connects, so Remote Screen windows can hydrate from [machines] (#21529). */
    val remoteScreenCredentials: RemoteScreenCredentials? = null,
    val activeRemoteScreenMachineId: String? = null,
    val drafts: Map<SessionKey, String> = emptyMap(),
    val optimisticMessages: Map<SessionKey, List<OptimisticMessage>> = emptyMap(),
    val expandedToolGroups: Set<String> = emptySet(),
    val terminalSnapshots: Map<SessionKey, TerminalSnapshot> = emptyMap(),
    val voiceOrb: VoiceOrbState = VoiceOrbState.Idle,
    val selectedLanguageTag: String = "",
    val pairingLinkInput: String = "",
    val pairingTokenInput: String = "",
    val pairingStatus: PairingStatus = PairingStatus.Idle,
    val pendingPairLinkConfirmation: String? = null,
    val bannerNotice: String? = null,
) {
    /** Fallback active remote screen target when a detached window opens without an explicit bundle machine_id. */
    val remoteScreenTarget: RemoteScreenTarget?
        get() = RemoteScreenTargets.resolveUnbound(this)

    /** The target for a window bound to [machineId]: explicit, else hydrated from the machine list; never another machine. */
    fun remoteScreenTargetFor(machineId: String): RemoteScreenTarget? = RemoteScreenTargets.resolve(this, machineId)

    val voiceListening: Boolean
        get() = voiceOrb.isListening
    /** Authoritative pending interactions sorted oldest-first (matching visionOS Needs You order). */
    val actionableInteractions: List<Interaction>
        get() = pendingInteractions
            .filterNot { it.isDisplayMirror || it.isSupervisorHeld }
            .sortedBy { parseTime(it.createdAt)?.toEpochMilli() ?: Long.MAX_VALUE }

    val needsYouCount: Int
        get() = actionableInteractions.size

    val assistantSessions: List<Session>
        get() = sessions.filter { it.assistant }.sortedByDescending { parseTime(it.updatedAt)?.toEpochMilli() ?: 0L }

    val agentSessions: List<Session>
        get() = sessions
            .filter { !it.assistant }
            .sortedWith(compareBy<Session>({ it.foldedState.priority }, { -(parseTime(it.updatedAt)?.toEpochMilli() ?: 0L) }))

    val filteredAgentSessions: List<Session>
        get() = agentSessions.filter { session ->
            val machineOk = selectedMachineFilterId == null || session.machineId == selectedMachineFilterId
            val stateOk = when (agentFilter) {
                AgentQuickFilter.All -> true
                AgentQuickFilter.NeedsYou -> session.foldedState == AgentState.NeedsYou
                AgentQuickFilter.Working -> session.foldedState == AgentState.Working
            }
            machineOk && stateOk
        }

    val activeAssistantSession: Session?
        get() = selectedAssistantSessionKey?.let { key -> assistantSessions.firstOrNull { it.key == key } }
            ?: mainAssistantSessionId?.let { id -> assistantSessions.firstOrNull { it.sessionId == id } }
            ?: assistantSessions.firstOrNull()
}

/**
 * Projects raw wire items + optimistic local bubbles into UI rows while enforcing Super Rule 2:
 * tool calls, thinking, and folded runs collapse into a single summary row by default.
 */
fun projectTranscriptRows(
    items: List<Item>,
    optimistic: List<OptimisticMessage>,
): List<TranscriptRow> {
    val rows = mutableListOf<TranscriptRow>()
    val pendingSteps = mutableListOf<ToolStepSummary>()

    fun flushTools() {
        if (pendingSteps.isEmpty()) return
        val groupId = "tools-${pendingSteps.first().id}"
        rows += TranscriptRow.ToolGroupRow(stableId = groupId, steps = pendingSteps.toList())
        pendingSteps.clear()
    }

    for (item in items.sortedBy { it.seq }) {
        when (item.kind) {
            "tool_use", "tool_result", "thinking", "fold" -> {
                val count = item.fold?.let { maxOf(1, it.tools + it.thoughts + it.items) } ?: 1
                val stepName = item.toolName?.takeIf(String::isNotBlank) ?: item.kind
                val stepDetail = item.text?.trim()?.take(180).orEmpty()
                if (item.kind == "fold" && count > 1) {
                    repeat(count) { idx ->
                        pendingSteps += ToolStepSummary(
                            id = "${item.id}-$idx",
                            name = stepName,
                            detail = if (idx == 0) stepDetail else "",
                            isError = item.isError == true,
                        )
                    }
                } else {
                    pendingSteps += ToolStepSummary(
                        id = item.id,
                        name = stepName,
                        detail = stepDetail,
                        isError = item.isError == true,
                    )
                }
            }
            "text", "notice", "recap" -> {
                val body = item.text?.trim().orEmpty()
                if (body.isEmpty()) continue
                flushTools()
                rows += TranscriptRow.MessageRow(
                    stableId = item.id,
                    isUser = item.role == "user",
                    text = body,
                    timestamp = item.ts,
                )
            }
            else -> Unit
        }
    }
    flushTools()

    val echoedIds = items.mapNotNull { it.clientMsgId ?: it.id }.toSet()
    for (msg in optimistic) {
        if (msg.clientMessageId in echoedIds) continue
        rows += TranscriptRow.MessageRow(
            stableId = "opt-${msg.clientMessageId}",
            isUser = true,
            text = msg.text,
            timestamp = null,
            optimisticStatus = msg.status,
        )
    }
    return rows
}
