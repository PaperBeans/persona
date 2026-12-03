package persona.spacepro.state

import android.content.Context
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import android.Manifest
import android.content.pm.PackageManager
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.put
import persona.core.contracts.Endpoint
import persona.core.contracts.HubScope
import persona.core.contracts.Interaction
import persona.core.contracts.InteractionEvent
import persona.core.contracts.InteractionResolvedEvent
import persona.core.contracts.Item
import persona.core.contracts.ItemsEvent
import persona.core.contracts.Machine
import persona.core.contracts.MachinesEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionsEvent
import persona.core.contracts.TerminalEvent
import persona.core.contracts.api.ChatTransport
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.ItemsQuery
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.TerminalSize
import persona.core.demo.DemoHub
import persona.core.demo.fromAssets
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerBuilder
import persona.core.domain.answer.AnswerContext
import persona.core.domain.answer.AnswerDraft
import persona.core.hub.HttpMessageTransport
import persona.core.hub.HubChatTransport
import persona.core.hub.HubConnectionConfig
import persona.core.hub.HubNetwork
import persona.core.hub.HubPairingClient
import persona.core.hub.HubTerminalTransport
import persona.core.hub.OkHttpHubConnection
import persona.core.terminal.ScrollbackGrid
import persona.core.terminal.TerminalText
import persona.spacepro.BuildConfig
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.pairing.PairingInputParser
import persona.spacepro.pairing.QrPairingScanActivity
import persona.spacepro.voice.VoiceEffect
import persona.spacepro.voice.VoiceOrbEvent
import persona.spacepro.voice.VoiceOrbReducer
import persona.spacepro.voice.VoicePermissionActivity
import persona.spacepro.voice.VoiceRecognizer
import java.util.UUID

/**
 * Single state holder coordinating Persona's native PICO Space Pro multi-window cockpit.
 * Reuses Persona's real `:core:contracts`, `:core:domain`, `:core:hub`, `:core:demo`, and `:core:terminal`.
 */
class SpatialAppController(
    private val scope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.IO),
) {
    private val _state = MutableStateFlow(SpatialUiState())
    val state: StateFlow<SpatialUiState> = _state.asStateFlow()

    private var activeDemoHub: DemoHub? = null
    private var activeLiveConnection: OkHttpHubConnection? = null
    private var activeChatTransport: ChatTransport? = null
    private var activeMessageTransport: MessageTransport? = null
    private var activeTerminalTransport: HubTerminalTransport? = null
    private var activeHubScope: HubScope? = null
    private var activeHubUrl: String? = null
    private var activeToken: String? = null
    private var activeFingerprint: String? = null
    private var activeSystemOrigins: Set<String> = emptySet()
    private var hubJob: Job? = null
    private var hubCoroutineScope: CoroutineScope? = null
    private var pairingJob: Job? = null
    private var eventCollectorJob: Job? = null
    private var noticeCollectorJob: Job? = null
    private var connectionStateJob: Job? = null
    private val terminalGridsLock = Any()
    private val terminalGrids = mutableMapOf<SessionKey, ScrollbackGrid>()
    private val subscribedSessions = mutableSetOf<SessionKey>()
    private val activeTerminalSessions = mutableSetOf<SessionKey>()
    private val detachedAgentWindows = mutableSetOf<SessionKey>()
    /** Grid each terminal panel measured itself at (guarded by [terminalGridsLock]); 88×26 until measured. */
    private val terminalViewports = mutableMapOf<SessionKey, TerminalSize>()
    /** Which visible panel of a session sets its terminal size (guarded by [terminalGridsLock]). */
    private val terminalViewportArbiter = TerminalViewportArbiter()
    /** The command typed so far on each Demo terminal's prompt line (guarded by [terminalGridsLock]). */
    private val demoTerminalLines = mutableMapOf<SessionKey, String>()
    private var voiceRecognizer: VoiceRecognizer? = null

    /** One terminal key request, queued so keystrokes reach the hub in the order they were typed. */
    private class TerminalKeySend(
        val transport: HubTerminalTransport,
        val hubScope: HubScope?,
        val sessionKey: SessionKey,
        val keys: List<String>,
        val text: String,
    )
    private val terminalKeyQueue = Channel<TerminalKeySend>(Channel.UNLIMITED)

    init {
        scope.launch { drainTerminalKeys() }
    }

    private suspend fun drainTerminalKeys() {
        for (send in terminalKeyQueue) {
            val failed = runCatching { send.transport.keys(send.sessionKey, send.keys, send.text) }.exceptionOrNull()
            if (failed is CancellationException) throw failed
            if (failed != null && activeHubScope === send.hubScope) {
                _state.update { it.copy(bannerNotice = failed.message ?: failed.javaClass.simpleName) }
            }
        }
    }

    private val retryOpIds = mutableMapOf<SessionKey, Pair<String, String>>()

    fun bootstrap(context: Context) {
        val savedLang = SpatialLocale.loadSavedSelection(context)
        _state.update { it.copy(selectedLanguageTag = savedLang) }
        restoreSavedHubIfPresent(context)
    }

    fun selectPrimaryDestination(destination: PrimaryDestination) {
        _state.update { it.copy(primaryDestination = destination, settingsOpen = false) }
    }

    fun openSettings(section: SettingsSection = SettingsSection.Connection) {
        _state.update { it.copy(settingsOpen = true, settingsSection = section) }
    }

    fun closeSettings() {
        _state.update { it.copy(settingsOpen = false) }
    }

    fun selectSettingsSection(section: SettingsSection) {
        _state.update { it.copy(settingsSection = section) }
    }

    fun openManualPairingSettings() {
        _state.update { it.copy(settingsOpen = true, settingsSection = SettingsSection.Connection) }
    }

    fun updatePairingLinkInput(value: String) {
        _state.update { it.copy(pairingLinkInput = value, pairingStatus = PairingStatus.Idle) }
    }

    fun updatePairingTokenInput(value: String) {
        _state.update { it.copy(pairingTokenInput = value, pairingStatus = PairingStatus.Idle) }
    }

    fun setLanguageSelection(context: Context, tag: String) {
        SpatialLocale.saveSelection(context, tag)
        _state.update { it.copy(selectedLanguageTag = tag) }
        if (_state.value.workspaceMode == WorkspaceMode.Demo) {
            enterDemo(SpatialLocale.wrapContext(context, tag))
        }
    }

    fun dismissBannerNotice() {
        _state.update { it.copy(bannerNotice = null) }
    }

    fun selectAssistantSession(sessionKey: SessionKey) {
        val previous = _state.value.selectedAssistantSessionKey
        _state.update { it.copy(selectedAssistantSessionKey = sessionKey, settingsOpen = false) }
        if (previous != null && previous != sessionKey) {
            unsubscribeSessionIfUnused(previous)
        }
        subscribeSessionLive(sessionKey)
        loadSessionItems(sessionKey)
    }

    fun selectMachineFilter(machineId: String?) {
        _state.update { it.copy(selectedMachineFilterId = machineId) }
    }

    fun selectAgentFilter(filter: AgentQuickFilter) {
        _state.update { it.copy(agentFilter = filter) }
    }

    fun updateDraft(sessionKey: SessionKey, draft: String) {
        _state.update { current ->
            current.copy(drafts = current.drafts + (sessionKey to draft))
        }
    }

    fun toggleToolGroupExpanded(groupId: String) {
        _state.update { current ->
            val updated = if (groupId in current.expandedToolGroups) {
                current.expandedToolGroups - groupId
            } else {
                current.expandedToolGroups + groupId
            }
            current.copy(expandedToolGroups = updated)
        }
    }

    fun markPlanReviewed(interactionId: String) {
        _state.update { it.copy(reviewedPlanIds = it.reviewedPlanIds + interactionId) }
    }

    fun openAgentInSubwindow(sessionKey: SessionKey, tab: SubwindowTab = SubwindowTab.Terminal) {
        val previous = (_state.value.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey
        _state.update {
            it.copy(
                selectedAgentSessionKey = sessionKey,
                subwindowMode = SubwindowMode.AgentInspector(sessionKey, tab),
            )
        }
        // Unsubscribe AFTER state updates so stillOpenInMain reflects the new subwindow target.
        if (previous != null && previous != sessionKey) {
            unsubscribeTerminalIfUnused(previous)
            unsubscribeSessionIfUnused(previous)
        }
        subscribeSessionLive(sessionKey)
        loadSessionItems(sessionKey)
        ensureTerminalPreview(sessionKey)
    }

    fun switchSubwindowTab(tab: SubwindowTab) {
        _state.update { current ->
            val mode = current.subwindowMode as? SubwindowMode.AgentInspector ?: return@update current
            current.copy(subwindowMode = mode.copy(tab = tab))
        }
    }

    fun closeSubwindow() {
        val closingKey = (_state.value.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey
        _state.update { it.copy(subwindowMode = SubwindowMode.None) }
        if (closingKey != null) {
            unsubscribeTerminalIfUnused(closingKey)
            unsubscribeSessionIfUnused(closingKey)
        }
    }

    fun openPicoHooksSubwindow() {
        val closingKey = (_state.value.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey
        _state.update { it.copy(subwindowMode = SubwindowMode.PicoHooks) }
        if (closingKey != null) {
            unsubscribeTerminalIfUnused(closingKey)
            unsubscribeSessionIfUnused(closingKey)
        }
    }

    /** Matches visionOS Needs You behavior: jumps to oldest pending interaction, or cycles to the next one. */
    fun reviewNextNeedsYou() {
        val closingKey = (_state.value.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey
        val pending = _state.value.actionableInteractions
        if (pending.isEmpty()) {
            _state.update { it.copy(subwindowMode = SubwindowMode.NeedsYouReviewer(null)) }
            if (closingKey != null) {
                unsubscribeTerminalIfUnused(closingKey)
                unsubscribeSessionIfUnused(closingKey)
            }
            return
        }
        val currentId = (_state.value.subwindowMode as? SubwindowMode.NeedsYouReviewer)?.interactionId
        val currentIdx = pending.indexOfFirst { it.id == currentId }
        val next = if (currentIdx >= 0 && pending.size > 1) {
            pending[(currentIdx + 1) % pending.size]
        } else {
            pending.first()
        }
        _state.update {
            it.copy(
                selectedAgentSessionKey = next.sessionKey,
                subwindowMode = SubwindowMode.NeedsYouReviewer(next.id),
            )
        }
        if (closingKey != null) {
            unsubscribeTerminalIfUnused(closingKey)
            unsubscribeSessionIfUnused(closingKey)
        }
        subscribeSessionLive(next.sessionKey)
        loadSessionItems(next.sessionKey)
    }

    fun popOutAgentWindow(context: Context, sessionKey: SessionKey) {
        _state.update {
            it.copy(
                selectedAgentSessionKey = sessionKey,
                poppedAgentWindowKey = sessionKey,
            )
        }
        subscribeSessionLive(sessionKey)
        loadSessionItems(sessionKey)
        ensureTerminalPreview(sessionKey)
        PicoOsHooks.openDetachedAgentWindow(context, sessionKey.machineId, sessionKey.sessionId)
    }

    fun attachDetachedAgentWindow(sessionKey: SessionKey) {
        synchronized(terminalGridsLock) {
            detachedAgentWindows += sessionKey
        }
        subscribeSessionLive(sessionKey)
        loadSessionItems(sessionKey)
        ensureTerminalPreview(sessionKey)
    }

    fun detachAgentWindow(sessionKey: SessionKey) {
        synchronized(terminalGridsLock) {
            detachedAgentWindows -= sessionKey
        }
        unsubscribeTerminalIfUnused(sessionKey)
        unsubscribeSessionIfUnused(sessionKey)
    }

    fun openRemoteScreenWindow(context: Context, machine: Machine) {
        val isDemo = _state.value.workspaceMode == WorkspaceMode.Demo
        val existing = _state.value.remoteScreenTargets[machine.id]
        val liveUrl = activeLiveConnection?.route?.value?.endpoint?.url ?: activeHubUrl
        val isSystemTrusted = RemoteScreenTargets.systemTrusted(activeFingerprint, liveUrl, activeSystemOrigins)
        val target = RemoteScreenTarget(
            machineId = machine.id,
            machineName = machine.displayName,
            hubUrl = liveUrl,
            bearerToken = activeToken,
            hubFingerprint = activeFingerprint,
            systemTrusted = isSystemTrusted,
            demoMode = isDemo,
            viewOnly = existing?.viewOnly ?: true,
        )
        _state.update { current ->
            current.copy(
                remoteScreenTargets = current.remoteScreenTargets + (machine.id to target),
                activeRemoteScreenMachineId = machine.id,
            )
        }
        PicoOsHooks.openDetachedRemoteScreenWindow(context, machine.id)
    }

    fun toggleRemoteScreenViewOnly(machineId: String? = null) {
        _state.update { current ->
            val target = machineId?.let(current::remoteScreenTargetFor)
                ?: current.remoteScreenTarget
                ?: return@update current
            val updated = target.copy(viewOnly = !target.viewOnly)
            current.copy(remoteScreenTargets = current.remoteScreenTargets + (target.machineId to updated))
        }
    }

    /** The orb's Listen / Stop button: starts or stops the headset's speech recognizer (#21529). */
    fun toggleVoiceListening(context: Context) {
        onVoiceEvent(context.applicationContext, VoiceOrbEvent.Tapped)
    }

    /** The microphone prompt's answer from [VoicePermissionActivity]. */
    fun onVoicePermissionResult(context: Context, granted: Boolean) {
        if (granted) {
            if (_state.value.voiceOrb.isListening) startVoiceRecognizer(context.applicationContext)
        } else {
            onVoiceEvent(context.applicationContext, VoiceOrbEvent.PermissionDenied)
        }
    }

    internal fun onVoiceEvent(context: Context, event: VoiceOrbEvent) {
        val languageTag = VoiceOrbReducer.recognizerLanguageTag(_state.value.selectedLanguageTag, systemLanguageTag(context))
        var effect: VoiceEffect? = null
        _state.update { current ->
            val (next, sideEffect) = VoiceOrbReducer.reduce(current.voiceOrb, event, languageTag)
            effect = sideEffect
            current.copy(voiceOrb = next)
        }
        when (val e = effect) {
            is VoiceEffect.StartRecognizer -> {
                if (context.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
                    startVoiceRecognizer(context)
                } else {
                    VoicePermissionActivity.launch(context)
                }
            }
            VoiceEffect.StopRecognizer -> runOnMain { voiceRecognizer?.stop() }
            is VoiceEffect.SendPrompt -> {
                val sent = dispatchVoicePrompt(e.text)
                onVoiceEvent(context, if (sent) VoiceOrbEvent.Dispatched else VoiceOrbEvent.NotConnected)
            }
            null -> Unit
        }
    }

    private fun startVoiceRecognizer(context: Context) {
        val languageTag = VoiceOrbReducer.recognizerLanguageTag(_state.value.selectedLanguageTag, systemLanguageTag(context))
        runOnMain {
            val recognizer = voiceRecognizer ?: VoiceRecognizer(context) { event -> onVoiceEvent(context, event) }
            voiceRecognizer = recognizer
            recognizer.start(languageTag)
        }
    }

    private fun systemLanguageTag(context: Context): String? =
        context.resources.configuration.locales.takeIf { !it.isEmpty }?.get(0)?.toLanguageTag()

    private fun runOnMain(block: () -> Unit) {
        scope.launch(Dispatchers.Main.immediate) { block() }
    }

    /** A quick prompt tapped on the orb: stops any listening first so the transcript is not sent as a second message. */
    fun dispatchQuickVoicePrompt(context: Context, prompt: String) {
        onVoiceEvent(context.applicationContext, VoiceOrbEvent.Cancelled)
        if (!dispatchVoicePrompt(prompt)) onVoiceEvent(context.applicationContext, VoiceOrbEvent.NotConnected)
    }

    /** Closing the orb's window ends listening; nothing heard afterwards is sent. */
    fun cancelVoice(context: Context) {
        onVoiceEvent(context.applicationContext, VoiceOrbEvent.Cancelled)
    }

    /** Sends [prompt] to the Assistant; false when there is no Assistant conversation to send it to yet. */
    fun dispatchVoicePrompt(prompt: String): Boolean {
        val target = _state.value.activeAssistantSession?.key ?: return false
        if (activeMessageTransport == null) return false
        _state.update { it.copy(primaryDestination = PrimaryDestination.Assistant) }
        sendMessage(target, prompt)
        return true
    }

    fun enterDemo(context: Context) {
        teardownActiveHub()
        val childScope = createHubCoroutineScope()
        val localizedContext = SpatialLocale.wrapContext(context)
        childScope.launch {
            val demo = DemoHub.fromAssets(localizedContext, childScope)
            activeDemoHub = demo
            activeChatTransport = demo
            activeMessageTransport = demo
            activeHubScope = demo.hubScope
            activeHubUrl = null
            activeToken = null
            activeFingerprint = null
            activeSystemOrigins = emptySet()

            val assistantInfo = runCatching { demo.assistant() }.getOrNull()
            val mainId = (assistantInfo?.get("main") as? JsonPrimitive)?.contentOrNull
            val machines = runCatching { demo.machines() }.getOrDefault(emptyList())
            val sessions = runCatching { demo.sessions() }.getOrDefault(emptyList())
            val interactions = runCatching { demo.interactions() }.getOrDefault(emptyList())
            val initialAssistant = sessions.firstOrNull { it.assistant && it.sessionId == mainId }
                ?: sessions.firstOrNull { it.assistant }
            val initialAgent = sessions.firstOrNull { !it.assistant }
            val initialScreen = machines.firstOrNull()?.let { m ->
                RemoteScreenTarget(
                    machineId = m.id,
                    machineName = m.displayName,
                    demoMode = true,
                    viewOnly = true,
                )
            }

            _state.update { current ->
                SpatialUiState(
                    workspaceMode = WorkspaceMode.Demo,
                    primaryDestination = current.primaryDestination,
                    selectedLanguageTag = current.selectedLanguageTag,
                    machines = machines,
                    sessions = sessions,
                    mainAssistantSessionId = mainId,
                    selectedAssistantSessionKey = initialAssistant?.key,
                    selectedAgentSessionKey = initialAgent?.key,
                    pendingInteractions = interactions,
                    remoteScreenTargets = initialScreen?.let { mapOf(it.machineId to it) }.orEmpty(),
                    remoteScreenCredentials = RemoteScreenTargets.demoCredentials,
                    activeRemoteScreenMachineId = initialScreen?.machineId,
                )
            }

            initialAssistant?.key?.let(::loadSessionItems)
            initialAgent?.key?.let { key ->
                loadSessionItems(key)
                ensureTerminalPreview(key)
            }

            attachHubCollectors(demo)
            noticeCollectorJob = childScope.launch {
                demo.notices.collect { note ->
                    _state.update { it.copy(bannerNotice = note) }
                }
            }
            demo.reconnect()
        }
    }

    fun exitDemo() {
        teardownActiveHub()
        _state.update {
            SpatialUiState(
                selectedLanguageTag = it.selectedLanguageTag,
                workspaceMode = WorkspaceMode.Unpaired,
            )
        }
    }

    fun onQrPairingScanned(context: Context, scannedText: String, confirmedReplace: Boolean = false) {
        val hasExistingHub = _state.value.workspaceMode is WorkspaceMode.Live ||
            SecureHubStore.hasStoredHub(context) ||
            SecureHubStore.load(context) != null
        if (!confirmedReplace && hasExistingHub) {
            _state.update {
                it.copy(
                    pairingLinkInput = scannedText,
                    pendingPairLinkConfirmation = scannedText,
                    settingsOpen = true,
                    settingsSection = SettingsSection.Connection,
                    pairingStatus = PairingStatus.Idle,
                )
            }
            return
        }
        _state.update { it.copy(pairingLinkInput = scannedText, pendingPairLinkConfirmation = null) }
        pairFromInputs(context, scannedText, "")
    }

    fun confirmPendingPairLink(context: Context) {
        val link = _state.value.pendingPairLinkConfirmation ?: return
        onQrPairingScanned(context, link, confirmedReplace = true)
    }

    fun dismissPendingPairLink() {
        _state.update { it.copy(pendingPairLinkConfirmation = null) }
    }

    fun pairFromInputs(context: Context, rawLink: String = _state.value.pairingLinkInput, manualToken: String = _state.value.pairingTokenInput) {
        val parsed = PairingInputParser.parse(rawLink, manualToken)
        if (parsed == null) {
            _state.update { it.copy(pairingStatus = PairingStatus.Failed("invalid_input")) }
            return
        }
        pairingJob?.cancel()
        lateinit var launchedJob: Job
        launchedJob = scope.launch {
            _state.update {
                it.copy(
                    pairingStatus = PairingStatus.Connecting("probe"),
                    pendingPairLinkConfirmation = null,
                )
            }
            val addresses = listOf(parsed.url) + parsed.alternates
            var client: HubPairingClient? = null
            try {
                client = HubPairingClient(
                    expectedHubId = parsed.hubId,
                    fingerprint = parsed.fingerprint,
                    addresses = addresses,
                    version = BuildConfig.VERSION_NAME,
                    systemOrigins = parsed.systemOrigins,
                )
                val paired = client.pair(
                    token = parsed.token,
                    deviceName = "PICO Space Pro",
                ) { progress ->
                    if (isActive && pairingJob === launchedJob) {
                        _state.update { it.copy(pairingStatus = PairingStatus.Connecting(progress.stage.name)) }
                    }
                }
                // Fence completion if user switched to Demo, disconnected, or started a newer pairing attempt.
                if (!isActive || pairingJob !== launchedJob) return@launch
                val persisted = persistPairedHub(
                    context = context,
                    hubId = paired.hubId,
                    address = paired.address,
                    token = paired.token,
                    fingerprint = paired.fingerprint,
                    deviceId = paired.deviceId,
                    candidates = paired.candidates,
                    systemOrigins = paired.systemOrigins,
                )
                if (!persisted) {
                    _state.update {
                        it.copy(pairingStatus = PairingStatus.Failed("secure_storage_unavailable"))
                    }
                    return@launch
                }
                if (!isActive || pairingJob !== launchedJob) return@launch
                connectLiveHub(
                    hubId = paired.hubId,
                    address = paired.address,
                    token = paired.token,
                    fingerprint = paired.fingerprint,
                    deviceId = paired.deviceId,
                    candidates = paired.candidates,
                    systemOrigins = paired.systemOrigins,
                )
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (isActive && pairingJob === launchedJob) {
                    _state.update {
                        it.copy(pairingStatus = PairingStatus.Failed(error.message ?: error.javaClass.simpleName))
                    }
                }
            } finally {
                client?.close()
                if (pairingJob === launchedJob) {
                    pairingJob = null
                }
            }
        }
        pairingJob = launchedJob
    }

    fun disconnectHub(context: Context) {
        pairingJob?.cancel()
        pairingJob = null
        clearPersistedHub(context)
        teardownActiveHub()
        _state.update {
            SpatialUiState(
                selectedLanguageTag = it.selectedLanguageTag,
                workspaceMode = WorkspaceMode.Unpaired,
            )
        }
    }

    fun sendMessage(sessionKey: SessionKey, rawText: String) {
        val text = rawText.trim()
        val transport = activeMessageTransport ?: return
        val hubScope = activeHubScope ?: return
        val activeScope = hubCoroutineScope ?: scope
        if (text.isEmpty()) return

        // Reuse the same opId/clientMessageId when retrying an identical restored draft after NoReceipt.
        val clientMsgId = synchronized(terminalGridsLock) {
            val saved = retryOpIds[sessionKey]
            if (saved != null && saved.first == text) {
                saved.second
            } else {
                UUID.randomUUID().toString()
            }
        }
        val optimistic = OptimisticMessage(
            clientMessageId = clientMsgId,
            text = text,
            status = OptimisticStatus.Processing,
        )
        // Super Rule 5: immediate local feedback ("Processing") before network scheduling or model output.
        _state.update { current ->
            val prevList = current.optimisticMessages[sessionKey].orEmpty()
                .filterNot { it.clientMessageId == clientMsgId }
            current.copy(
                drafts = current.drafts + (sessionKey to ""),
                optimisticMessages = current.optimisticMessages + (sessionKey to (prevList + optimistic)),
            )
        }

        activeScope.launch {
            val result = runCatching {
                transport.send(
                    MessageRequest(
                        scope = hubScope,
                        session = sessionKey,
                        text = text,
                        clientMessageId = clientMsgId,
                        opId = clientMsgId,
                    ),
                )
            }.getOrElse { err ->
                MessageTransportResult.HubError(error = err.message, retryable = true)
            }
            if (activeHubScope !== hubScope) return@launch
            when (result) {
                MessageTransportResult.Accepted, MessageTransportResult.Kept -> {
                    synchronized(terminalGridsLock) { retryOpIds.remove(sessionKey) }
                    _state.update { current ->
                        val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                            if (it.clientMessageId == clientMsgId) it.copy(status = OptimisticStatus.Delivered) else it
                        }
                        current.copy(optimisticMessages = current.optimisticMessages + (sessionKey to updated))
                    }
                    loadSessionItems(sessionKey)
                }
                MessageTransportResult.Held -> {
                    synchronized(terminalGridsLock) { retryOpIds.remove(sessionKey) }
                    _state.update { current ->
                        val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                            if (it.clientMessageId == clientMsgId) it.copy(status = OptimisticStatus.Held) else it
                        }
                        current.copy(optimisticMessages = current.optimisticMessages + (sessionKey to updated))
                    }
                    loadSessionItems(sessionKey)
                }
                MessageTransportResult.NoReceipt, MessageTransportResult.NotSent -> {
                    // Preserve retryOpIds on both NoReceipt and offline NotSent so retries stay idempotent.
                    synchronized(terminalGridsLock) { retryOpIds[sessionKey] = text to clientMsgId }
                    val code = if (result == MessageTransportResult.NoReceipt) "no_receipt" else "not_sent"
                    _state.update { current ->
                        val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                            if (it.clientMessageId == clientMsgId) {
                                it.copy(status = OptimisticStatus.Failed, error = code)
                            } else it
                        }
                        val restoredDraft = current.drafts[sessionKey].orEmpty().ifEmpty { text }
                        current.copy(
                            drafts = current.drafts + (sessionKey to restoredDraft),
                            optimisticMessages = current.optimisticMessages + (sessionKey to updated),
                        )
                    }
                }
                else -> {
                    synchronized(terminalGridsLock) { retryOpIds.remove(sessionKey) }
                    val reason = (result as? MessageTransportResult.HubError)?.error
                    _state.update { current ->
                        val updated = current.optimisticMessages[sessionKey].orEmpty().map {
                            if (it.clientMessageId == clientMsgId) {
                                it.copy(status = OptimisticStatus.Failed, error = reason)
                            } else it
                        }
                        val restoredDraft = current.drafts[sessionKey].orEmpty().ifEmpty { text }
                        current.copy(
                            drafts = current.drafts + (sessionKey to restoredDraft),
                            optimisticMessages = current.optimisticMessages + (sessionKey to updated),
                        )
                    }
                }
            }
        }
    }

    fun resolveInteraction(
        interaction: Interaction,
        action: AnswerAction,
        draft: AnswerDraft = AnswerDraft(),
    ) {
        val transport = activeChatTransport ?: return
        val hubScope = activeHubScope ?: return
        val activeScope = hubCoroutineScope ?: scope
        val hasReviewedNonBlankPlan = !interaction.plan.isNullOrBlank() && interaction.id in _state.value.reviewedPlanIds
        val context = AnswerContext(
            fullPlanRead = interaction.kind != "plan" || hasReviewedNonBlankPlan,
        )
        val built = AnswerBuilder.build(interaction, action, draft, context)
        val resolution = built.resolution ?: return
        activeScope.launch {
            runCatching {
                transport.resolveOccurrence(interaction, resolution)
            }.onSuccess {
                if (activeHubScope !== hubScope) return@onSuccess
                _state.update { current ->
                    val remaining = current.pendingInteractions.filterNot { it.id == interaction.id }
                    val nextSubwindow = when (val mode = current.subwindowMode) {
                        is SubwindowMode.NeedsYouReviewer -> {
                            val nextId = remaining.firstOrNull { !it.isDisplayMirror && !it.isSupervisorHeld }?.id
                            SubwindowMode.NeedsYouReviewer(nextId)
                        }
                        else -> mode
                    }
                    current.copy(
                        pendingInteractions = remaining,
                        subwindowMode = nextSubwindow,
                    )
                }
                loadSessionItems(interaction.sessionKey)
            }.onFailure { err ->
                if (activeHubScope !== hubScope) return@onFailure
                _state.update { it.copy(bannerNotice = err.message ?: err.javaClass.simpleName) }
            }
        }
    }

    fun sendTerminalKeys(sessionKey: SessionKey, keys: List<String>, text: String = "") {
        val liveTerminal = activeTerminalTransport
        if (liveTerminal != null) {
            // A hardware keyboard sends one request per key: queue them so they cannot overtake each other (#21529).
            terminalKeyQueue.trySend(TerminalKeySend(liveTerminal, activeHubScope, sessionKey, keys, text))
            return
        }
        // Demo Mode: typed text joins the current prompt line and Enter submits it (herdr/orca key names).
        val snapshot = synchronized(terminalGridsLock) {
            val input = DemoTerminalInput.apply(demoTerminalLines[sessionKey].orEmpty(), keys, text)
            demoTerminalLines[sessionKey] = input.line
            if (input.bytes.isEmpty()) return
            val grid = terminalGrids.getOrPut(sessionKey) { createDemoTerminalGrid(sessionKey) }
            val size = terminalSizeForLocked(sessionKey)
            grid.apply(full = false, cols = size.cols, rows = size.rows, bytes = input.bytes.toByteArray(), keep = true)
            buildTerminalSnapshotLocked(grid, isLive = false)
        }
        publishTerminalSnapshot(sessionKey, snapshot)
    }

    /**
     * The terminal panel measured itself at [size]: remember it for later subscribes and, when it differs from the
     * grid the panel was drawn at, ask the hub to resize the terminal (`terminal_input` with `control`, #21529).
     * Demo terminals redraw their sample at the new width.
     */
    fun setTerminalViewport(sessionKey: SessionKey, role: TerminalPanelRole, size: TerminalSize) {
        val outcome = synchronized(terminalGridsLock) {
            terminalViewportArbiter.report(sessionKey, role, size)
        }
        // Only the driving panel sizes the terminal: a second panel of another size would fight it (#21529 review).
        if (!outcome.isDriver) return
        applyTerminalViewport(sessionKey, outcome.effective ?: return, outcome.changed)
    }

    /** A terminal panel left the screen; the session's next panel, if any, takes over the size. */
    fun releaseTerminalViewport(sessionKey: SessionKey, role: TerminalPanelRole) {
        val outcome = synchronized(terminalGridsLock) { terminalViewportArbiter.release(sessionKey, role) }
        if (outcome.changed) applyTerminalViewport(sessionKey, outcome.effective ?: return, arbiterChanged = true)
    }

    private fun applyTerminalViewport(sessionKey: SessionKey, size: TerminalSize, arbiterChanged: Boolean) {
        val changed = synchronized(terminalGridsLock) {
            val previous = terminalViewports.put(sessionKey, size)
            arbiterChanged || previous != size
        }
        val current = _state.value.terminalSnapshots[sessionKey]
        if (!changed && !TerminalGeometry.shouldResize(current, size)) return
        val liveTerminal = activeTerminalTransport
        if (liveTerminal != null) {
            val active = synchronized(terminalGridsLock) { sessionKey in activeTerminalSessions }
            if (active && TerminalGeometry.shouldResize(current, size)) {
                liveTerminal.input(sessionKey, "", size)
            }
            return
        }
        if (current == null || !TerminalGeometry.shouldResize(current, size)) return
        val snapshot = synchronized(terminalGridsLock) {
            val grid = createDemoTerminalGrid(sessionKey, size)
            terminalGrids[sessionKey] = grid
            demoTerminalLines.remove(sessionKey)
            buildTerminalSnapshotLocked(grid, isLive = false)
        }
        publishTerminalSnapshot(sessionKey, snapshot)
    }

    private fun terminalSizeForLocked(sessionKey: SessionKey): TerminalSize =
        terminalViewports[sessionKey] ?: TerminalGeometry.defaultSize

    fun handleIncomingCommand(context: Context, command: PicoOsHooks.ResolvedIntentCommand) {
        when (command) {
            PicoOsHooks.ResolvedIntentCommand.OpenAssistant -> selectPrimaryDestination(PrimaryDestination.Assistant)
            PicoOsHooks.ResolvedIntentCommand.OpenAgents -> selectPrimaryDestination(PrimaryDestination.Agents)
            PicoOsHooks.ResolvedIntentCommand.ReviewNeedsYou -> reviewNextNeedsYou()
            PicoOsHooks.ResolvedIntentCommand.StartQrPairing -> QrPairingScanActivity.launch(context)
            PicoOsHooks.ResolvedIntentCommand.EnterDemo -> enterDemo(context)
            is PicoOsHooks.ResolvedIntentCommand.PairLink -> onQrPairingScanned(context, command.link)
            is PicoOsHooks.ResolvedIntentCommand.OpenAgentWindow -> {
                val target = if (!command.machineId.isNullOrBlank() && !command.sessionId.isNullOrBlank()) {
                    SessionKey(command.machineId, command.sessionId)
                } else {
                    _state.value.agentSessions.firstOrNull()?.key
                }
                if (target != null) popOutAgentWindow(context, target)
            }
            is PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen -> {
                val requestedId = command.machineId?.trim()?.takeIf(String::isNotEmpty)
                val machine = if (requestedId != null) {
                    // Never fall back to opening a different machine when an explicit machineId is unknown.
                    _state.value.machines.firstOrNull { it.id == requestedId }
                } else {
                    _state.value.machines.firstOrNull { it.online }
                        ?: _state.value.machines.firstOrNull()
                }
                when {
                    machine != null -> openRemoteScreenWindow(context, machine)
                    // Cold start: the hub reconnect has not delivered machines yet. Open the window bound to the
                    // requested machine; it hydrates its target once that machine appears (#21529).
                    requestedId != null -> PicoOsHooks.openDetachedRemoteScreenWindow(context, requestedId)
                }
            }
        }
    }

    fun loadSessionItems(sessionKey: SessionKey) {
        val transport = activeChatTransport ?: return
        val hubScope = activeHubScope
        val activeScope = hubCoroutineScope ?: scope
        activeScope.launch {
            runCatching {
                transport.items(sessionKey, ItemsQuery())
            }.onSuccess { response ->
                if (activeHubScope !== hubScope) return@onSuccess
                _state.update { current ->
                    current.copy(itemsBySession = current.itemsBySession + (sessionKey to response.items))
                }
            }
        }
    }

    private fun subscribeSessionLive(sessionKey: SessionKey) {
        synchronized(terminalGridsLock) {
            subscribedSessions += sessionKey
        }
        val conn = activeLiveConnection ?: return
        sendSessionSubscribe(conn, sessionKey)
    }

    private fun sendSessionSubscribe(connection: OkHttpHubConnection, sessionKey: SessionKey) {
        val highestSeq = _state.value.itemsBySession[sessionKey]?.maxOfOrNull { it.seq }
        val subscribeMsg = buildJsonObject {
            put("type", "subscribe")
            put("machine_id", sessionKey.machineId)
            put("session_id", sessionKey.sessionId)
            if (highestSeq != null && highestSeq > 0L) {
                put("since_seq", highestSeq)
            }
        }
        connection.send(subscribeMsg)
    }

    private fun unsubscribeSessionIfUnused(sessionKey: SessionKey) {
        val current = _state.value
        val usedByAssistant = current.selectedAssistantSessionKey == sessionKey
        val usedByInspector = (current.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey == sessionKey
        val usedByReviewer = (current.subwindowMode as? SubwindowMode.NeedsYouReviewer)?.interactionId?.let { id ->
            current.pendingInteractions.firstOrNull { it.id == id }?.sessionKey == sessionKey
        } == true
        val shouldUnsubscribe = synchronized(terminalGridsLock) {
            val usedByDetached = sessionKey in detachedAgentWindows
            if (!usedByAssistant && !usedByInspector && !usedByReviewer && !usedByDetached && subscribedSessions.remove(sessionKey)) {
                true
            } else {
                false
            }
        }
        if (shouldUnsubscribe) {
            activeLiveConnection?.send(
                buildJsonObject {
                    put("type", "unsubscribe")
                    put("machine_id", sessionKey.machineId)
                    put("session_id", sessionKey.sessionId)
                },
            )
        }
    }

    private fun unsubscribeTerminalIfUnused(sessionKey: SessionKey) {
        val stillOpenInMain = (_state.value.subwindowMode as? SubwindowMode.AgentInspector)?.sessionKey == sessionKey
        val shouldUnsubscribe = synchronized(terminalGridsLock) {
            val stillDetached = sessionKey in detachedAgentWindows
            if (!stillOpenInMain && !stillDetached && activeTerminalSessions.remove(sessionKey)) {
                true
            } else {
                false
            }
        }
        if (shouldUnsubscribe) {
            activeTerminalTransport?.unsubscribe(sessionKey)
        }
    }

    private fun ensureTerminalPreview(sessionKey: SessionKey) {
        val liveTerminal = activeTerminalTransport
        val hubScope = activeHubScope
        val activeScope = hubCoroutineScope ?: scope
        if (liveTerminal != null) {
            synchronized(terminalGridsLock) {
                activeTerminalSessions += sessionKey
            }
            activeScope.launch {
                runCatching { liveTerminal.screen(sessionKey) }.onSuccess { screen ->
                    val stillActive = synchronized(terminalGridsLock) { sessionKey in activeTerminalSessions }
                    if (activeHubScope !== hubScope || !stillActive) return@onSuccess
                    val snapshot = synchronized(terminalGridsLock) {
                        val grid = terminalGrids.getOrPut(sessionKey) { ScrollbackGrid() }
                        val size = terminalSizeForLocked(sessionKey)
                        grid.apply(
                            full = true,
                            cols = size.cols,
                            rows = size.rows,
                            bytes = screen.text.toByteArray(),
                            keep = false,
                        )
                        buildTerminalSnapshotLocked(grid, isLive = true)
                    }
                    publishTerminalSnapshot(sessionKey, snapshot)
                }
                val stillActive = synchronized(terminalGridsLock) { sessionKey in activeTerminalSessions }
                if (activeHubScope !== hubScope || !stillActive) return@launch
                val subscribed = liveTerminal.subscribe(
                    key = sessionKey,
                    epoch = null,
                    after = 0,
                    size = synchronized(terminalGridsLock) { terminalSizeForLocked(sessionKey) },
                    takeover = false,
                )
                if (!subscribed && sessionKey !in _state.value.terminalSnapshots) {
                    val snapshot = synchronized(terminalGridsLock) {
                        val grid = terminalGrids.getOrPut(sessionKey) { createDemoTerminalGrid(sessionKey) }
                        buildTerminalSnapshotLocked(grid, isLive = false)
                    }
                    publishTerminalSnapshot(sessionKey, snapshot)
                }
            }
            return
        }
        val snapshot = synchronized(terminalGridsLock) {
            val grid = terminalGrids.getOrPut(sessionKey) { createDemoTerminalGrid(sessionKey) }
            buildTerminalSnapshotLocked(grid, isLive = false)
        }
        publishTerminalSnapshot(sessionKey, snapshot)
    }

    private fun createDemoTerminalGrid(
        sessionKey: SessionKey,
        size: TerminalSize = terminalSizeForLocked(sessionKey),
    ): ScrollbackGrid {
        val session = _state.value.sessions.firstOrNull { it.key == sessionKey }
        val title = session?.displayTitle ?: sessionKey.sessionId
        val machine = _state.value.machines.firstOrNull { it.id == sessionKey.machineId }?.displayName
            ?: sessionKey.machineId
        val sample = buildString {
            append("persona-node · ").append(machine).append(" · ").append(title).append("\r\n")
            append("------------------------------------------------------------\r\n")
            append("$ git status -sb\r\n")
            append("## main...origin/main\r\n")
            append("$ ./gradlew :spacepro:testDebugUnitTest\r\n")
            append("BUILD SUCCESSFUL in 4s\r\n")
            append("agent> Waiting for approval in Spatial Subwindow...\r\n")
            append("$ ")
        }
        return ScrollbackGrid().apply {
            apply(
                full = true,
                cols = size.cols,
                rows = size.rows,
                bytes = sample.toByteArray(),
                keep = false,
            )
        }
    }

    internal fun applyTerminalEvent(event: TerminalEvent) {
        val key = SessionKey(event.machineId, event.sessionId)
        if (event.streamEnded) {
            _state.update { current ->
                val prev = current.terminalSnapshots[key]
                val updated = if (prev != null) {
                    current.terminalSnapshots + (key to prev.copy(isLive = false))
                } else {
                    current.terminalSnapshots
                }
                current.copy(
                    terminalSnapshots = updated,
                    bannerNotice = event.error?.takeIf(String::isNotBlank) ?: current.bannerNotice,
                )
            }
            return
        }
        val bytes = event.frameBytes ?: return
        val snapshot = synchronized(terminalGridsLock) {
            val grid = terminalGrids.getOrPut(key) { ScrollbackGrid() }
            val cols = (if (event.cols > 0) event.cols else (grid.cols.takeIf { it > 0 } ?: terminalSizeForLocked(key).cols)).coerceIn(1, MAX_TERMINAL_DIM)
            val rows = (if (event.rows > 0) event.rows else (grid.rows.takeIf { it > 0 } ?: terminalSizeForLocked(key).rows)).coerceIn(1, MAX_TERMINAL_DIM)
            grid.apply(
                full = event.full,
                cols = cols,
                rows = rows,
                bytes = bytes,
                keep = !event.full,
            )
            buildTerminalSnapshotLocked(grid, isLive = true)
        }
        publishTerminalSnapshot(key, snapshot)
    }

    private fun buildTerminalSnapshotLocked(grid: ScrollbackGrid, isLive: Boolean): TerminalSnapshot {
        val shown = TerminalText.shownRows(grid.screen, grid.cursor?.row)
        val plain = TerminalText.readable(TerminalText.plain(grid.screen.take(shown)))
        return TerminalSnapshot(
            cols = grid.cols,
            rows = grid.rows,
            lines = plain.lines(),
            isLive = isLive,
        )
    }

    private fun publishTerminalSnapshot(sessionKey: SessionKey, snapshot: TerminalSnapshot) {
        _state.update { current ->
            current.copy(terminalSnapshots = current.terminalSnapshots + (sessionKey to snapshot))
        }
    }

    private fun createHubCoroutineScope(): CoroutineScope {
        hubJob?.cancel()
        val childJob = SupervisorJob(scope.coroutineContext[Job])
        val childScope = CoroutineScope(scope.coroutineContext + childJob)
        hubJob = childJob
        hubCoroutineScope = childScope
        return childScope
    }

    private fun connectLiveHub(
        hubId: String,
        address: String,
        token: String,
        fingerprint: String?,
        deviceId: String?,
        candidates: List<String> = emptyList(),
        systemOrigins: Set<String> = emptySet(),
    ) {
        teardownActiveHub(cancelPairing = false)
        val childScope = createHubCoroutineScope()
        val hubScope = HubScope(hubId, UUID.randomUUID().toString())
        val endpoints = (listOf(address) + candidates)
            .map(String::trim)
            .filter(String::isNotEmpty)
            .distinct()
            .map { Endpoint(it, "manual") }
        val config = HubConnectionConfig(
            hubId = hubId,
            fingerprint = fingerprint,
            token = token,
            endpoints = endpoints,
            version = BuildConfig.VERSION_NAME,
            systemOrigins = systemOrigins,
            deviceId = deviceId,
        )
        val connection = OkHttpHubConnection(
            config = config,
            initialNetwork = HubNetwork(id = "spacepro", available = true),
            onReady = { conn ->
                refreshLiveSnapshot(conn)
            },
        )
        val chatTransport = HubChatTransport(connection)
        val messageTransport = HttpMessageTransport(hubScope, connection, childScope)
        val terminalTransport = HubTerminalTransport(connection)

        activeLiveConnection = connection
        activeChatTransport = chatTransport
        activeMessageTransport = messageTransport
        activeTerminalTransport = terminalTransport
        activeHubScope = hubScope
        activeHubUrl = address
        activeToken = token
        activeFingerprint = fingerprint
        activeSystemOrigins = systemOrigins

        _state.update { current ->
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(address, hubId, ConnectionState.Connecting),
                primaryDestination = current.primaryDestination,
                selectedLanguageTag = current.selectedLanguageTag,
                remoteScreenCredentials = RemoteScreenTargets.credentialsFor(address, token, fingerprint, systemOrigins),
            )
        }

        attachHubCollectors(connection)
        connectionStateJob?.cancel()
        connectionStateJob = childScope.launch {
            connection.state.collect { connState ->
                _state.update { current ->
                    val mode = current.workspaceMode as? WorkspaceMode.Live ?: return@update current
                    current.copy(workspaceMode = mode.copy(connectionState = connState))
                }
            }
        }
    }

    private suspend fun refreshLiveSnapshot(connection: OkHttpHubConnection) {
        if (activeLiveConnection !== connection) return
        val transport = activeChatTransport ?: return
        val machines = try {
            transport.machines()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            emptyList()
        }
        val sessions = try {
            transport.sessions()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            emptyList()
        }
        val interactions = try {
            transport.interactions()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            emptyList()
        }
        if (activeLiveConnection !== connection) return
        (activeMessageTransport as? HttpMessageTransport)?.onReady()
        val initialAssistant = sessions.firstOrNull { it.assistant }
        _state.update { current ->
            current.copy(
                machines = machines,
                sessions = sessions,
                selectedAssistantSessionKey = current.selectedAssistantSessionKey ?: initialAssistant?.key,
                pendingInteractions = interactions,
            )
        }
        if (activeLiveConnection !== connection) return
        initialAssistant?.key?.let { key ->
            synchronized(terminalGridsLock) { subscribedSessions += key }
            loadSessionItems(key)
        }
        // Re-subscribe all opened Assistant/Agent sessions and active terminals across reconnects.
        val sessionsToSubscribe = synchronized(terminalGridsLock) { subscribedSessions.toList() }
        sessionsToSubscribe.forEach { key ->
            if (activeLiveConnection !== connection) return
            sendSessionSubscribe(connection, key)
        }
        val terminalsToResubscribe = synchronized(terminalGridsLock) { activeTerminalSessions.toList() }
        val liveTerminal = activeTerminalTransport
        if (liveTerminal != null && activeLiveConnection === connection) {
            terminalsToResubscribe.forEach { key ->
                liveTerminal.subscribe(
                    key = key,
                    epoch = null,
                    after = 0,
                    size = synchronized(terminalGridsLock) { terminalSizeForLocked(key) },
                    takeover = false,
                )
            }
        }
    }

    private fun attachHubCollectors(connection: HubConnection) {
        eventCollectorJob?.cancel()
        val activeScope = hubCoroutineScope ?: scope
        eventCollectorJob = activeScope.launch {
            connection.events.collect { event ->
                when (event) {
                    is MachinesEvent -> _state.update { it.copy(machines = event.machines) }
                    is SessionsEvent -> _state.update { current ->
                        val others = current.sessions.filterNot { it.machineId == event.machineId }
                        current.copy(sessions = others + event.sessions)
                    }
                    is ItemsEvent -> _state.update { current ->
                        val key = SessionKey(event.machineId, event.sessionId)
                        val existing = current.itemsBySession[key].orEmpty()
                        val merged = (existing + event.items)
                            .associateBy { it.id }
                            .values
                            .sortedBy { it.seq }
                        current.copy(itemsBySession = current.itemsBySession + (key to merged))
                    }
                    is InteractionEvent -> _state.update { current ->
                        val others = current.pendingInteractions.filterNot { it.id == event.interaction.id }
                        current.copy(pendingInteractions = others + event.interaction)
                    }
                    is InteractionResolvedEvent -> _state.update { current ->
                        current.copy(pendingInteractions = current.pendingInteractions.filterNot { it.id == event.id })
                    }
                    is TerminalEvent -> applyTerminalEvent(event)
                    else -> Unit
                }
            }
        }
    }

    private fun teardownActiveHub(cancelPairing: Boolean = true) {
        // The workspace is replaced: release the microphone; the rebuilt state starts with an idle orb.
        runOnMain { voiceRecognizer?.stop() }
        if (cancelPairing) {
            pairingJob?.cancel()
            pairingJob = null
        }
        eventCollectorJob?.cancel()
        noticeCollectorJob?.cancel()
        connectionStateJob?.cancel()
        hubJob?.cancel()
        eventCollectorJob = null
        noticeCollectorJob = null
        connectionStateJob = null
        hubJob = null
        hubCoroutineScope = null
        activeDemoHub?.close()
        activeDemoHub = null
        activeLiveConnection?.close()
        activeLiveConnection = null
        activeChatTransport = null
        activeMessageTransport = null
        activeTerminalTransport = null
        activeHubScope = null
        activeHubUrl = null
        activeToken = null
        activeFingerprint = null
        activeSystemOrigins = emptySet()
        synchronized(terminalGridsLock) {
            terminalGrids.clear()
            demoTerminalLines.clear()
            subscribedSessions.clear()
            activeTerminalSessions.clear()
            retryOpIds.clear()
        }
    }

    private fun persistPairedHub(
        context: Context,
        hubId: String,
        address: String,
        token: String,
        fingerprint: String?,
        deviceId: String?,
        candidates: List<String> = emptyList(),
        systemOrigins: Set<String> = emptySet(),
    ): Boolean = SecureHubStore.save(
        context,
        SecureHubStore.StoredHub(
            hubId = hubId,
            address = address,
            token = token,
            fingerprint = fingerprint,
            deviceId = deviceId,
            candidates = candidates,
            systemOrigins = systemOrigins,
        ),
    )

    private fun clearPersistedHub(context: Context) {
        SecureHubStore.clear(context)
    }

    private fun restoreSavedHubIfPresent(context: Context) {
        val stored = SecureHubStore.load(context) ?: return
        connectLiveHub(
            hubId = stored.hubId,
            address = stored.address,
            token = stored.token,
            fingerprint = stored.fingerprint,
            deviceId = stored.deviceId,
            candidates = stored.candidates,
            systemOrigins = stored.systemOrigins,
        )
    }

    companion object {
        private const val MAX_TERMINAL_DIM = 1000
        val shared: SpatialAppController = SpatialAppController()
    }
}
