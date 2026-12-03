package persona.spacepro.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Icon
import com.pico.spatial.ui.design.IconButton
import com.pico.spatial.ui.design.LocalContentColor
import com.pico.spatial.ui.design.NumberBadge
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.TitleBar
import com.pico.spatial.ui.design.windows.Subwindow
import com.pico.spatial.ui.design.windows.SubwindowPlacement
import com.pico.spatial.ui.design.windows.TabBar
import com.pico.spatial.ui.design.windows.Toolbar
import com.pico.spatial.ui.design.windows.ToolbarDefaults
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import com.pico.spatial.ui.platform.ViewPoint
import persona.core.contracts.api.ConnectionState
import persona.spacepro.R
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.pairing.QrPairingScanActivity
import persona.spacepro.state.PrimaryDestination
import persona.spacepro.state.SettingsSection
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SubwindowMode
import persona.spacepro.state.WorkspaceMode

/**
 * Primary Shared Space Planar WindowContainer (`persona_main_window`, 1280x780dp, ~1.75m reading distance).
 * Combines:
 * - Single viewpoint-following floating `TabBar` with Assistant and Agents only (Super Rule 3 / CE-012)
 * - Calm 300dp contextual glass master list for threads/computers + Settings entry (`>=60dp` targets, `>=16dp` spacing)
 * - Single page-owned `TitleBar` (CE-004 / CE-012)
 * - On-demand right `Subwindow` for live Agent terminal & approval review
 * - Single compact Z-elevated bottom `Toolbar` Needs You pill + concise spatial quick tools
 */
@Composable
fun MainCockpitWindow(
    controller: SpatialAppController,
    modifier: Modifier = Modifier,
) {
    val state by controller.state.collectAsState()
    val baseContext = LocalContext.current
    val localizedContext = remember(baseContext, state.selectedLanguageTag) {
        SpatialLocale.wrapContext(baseContext, state.selectedLanguageTag)
    }

    CompositionLocalProvider(LocalContext provides localizedContext) {
        CockpitContent(
            state = state,
            controller = controller,
            modifier = modifier,
        )
    }
}

@Composable
private fun CockpitContent(
    state: SpatialUiState,
    controller: SpatialAppController,
    modifier: Modifier,
) {
    val context = LocalContext.current
    val isRtl = LocalLayoutDirection.current == LayoutDirection.Rtl
    val followPoints = remember(isRtl) {
        setOf(ViewPoint.Front, if (isRtl) ViewPoint.Right else ViewPoint.Left)
    }

    Box(modifier = modifier.fillMaxSize()) {
        Row(modifier = Modifier.fillMaxSize()) {
            CockpitContextPane(
                state = state,
                controller = controller,
                onOpenRemoteScreen = { machine -> controller.openRemoteScreenWindow(context, machine) },
            )

            Column(modifier = Modifier.weight(1f).fillMaxHeight()) {
                CockpitTitleBar(
                    state = state,
                    onCloseSettings = controller::closeSettings,
                    onExitDemo = controller::exitDemo,
                )

                state.bannerNotice?.let { notice ->
                    NoticeStrip(notice = notice, onDismiss = controller::dismissBannerNotice)
                }

                Box(modifier = Modifier.weight(1f).fillMaxWidth()) {
                    when {
                        state.settingsOpen -> SettingsPane(
                            state = state,
                            onSelectSection = controller::selectSettingsSection,
                            onUpdateLink = controller::updatePairingLinkInput,
                            onUpdateToken = controller::updatePairingTokenInput,
                            onConnectHub = { controller.pairFromInputs(context) },
                            onDisconnectHub = { controller.disconnectHub(context) },
                            onConfirmPendingPairLink = { controller.confirmPendingPairLink(context) },
                            onDismissPendingPairLink = controller::dismissPendingPairLink,
                            onScanQr = { QrPairingScanActivity.launch(context) },
                            onEnterDemo = { controller.enterDemo(context) },
                            onExitDemo = controller::exitDemo,
                            onSelectLanguage = { tag -> controller.setLanguageSelection(context, tag) },
                            onLaunchSystemQr = {
                                if (!PicoOsHooks.launchPicoSystemQrCenter(context)) {
                                    QrPairingScanActivity.launch(context)
                                }
                            },
                            onOpenVoiceOrb = { PicoOsHooks.openVoiceOrbWindow(context) },
                        )

                        state.primaryDestination == PrimaryDestination.Assistant -> AssistantPane(
                            state = state,
                            onEnterDemo = { controller.enterDemo(context) },
                            onScanQr = { QrPairingScanActivity.launch(context) },
                            onOpenManualPairing = controller::openManualPairingSettings,
                            onUpdateDraft = controller::updateDraft,
                            onSendMessage = controller::sendMessage,
                            onToggleToolGroup = controller::toggleToolGroupExpanded,
                        )

                        else -> AgentsPane(
                            state = state,
                            onSelectFilter = controller::selectAgentFilter,
                            onInspectSession = { key -> controller.openAgentInSubwindow(key) },
                            onPopOutSession = { key -> controller.popOutAgentWindow(context, key) },
                            onOpenRemoteScreen = { machine -> controller.openRemoteScreenWindow(context, machine) },
                            onEnterDemo = { controller.enterDemo(context) },
                        )
                    }
                }
            }
        }

        // Super Rule 3: Assistant and Agents are the only primary destinations in the floating spatial TabBar.
        TabBar(followViewpoints = followPoints) {
            item(
                selected = !state.settingsOpen && state.primaryDestination == PrimaryDestination.Assistant,
                onClick = { controller.selectPrimaryDestination(PrimaryDestination.Assistant) },
                mainContent = {
                    Icon(
                        painter = painterResource(R.drawable.ic_spacepro_assistant),
                        contentDescription = stringResource(R.string.spacepro_nav_assistant),
                        tint = LocalContentColor.current,
                    )
                },
                supportContent = { Text(text = stringResource(R.string.spacepro_nav_assistant), style = spatialMetaStyle()) },
            )
            item(
                selected = !state.settingsOpen && state.primaryDestination == PrimaryDestination.Agents,
                onClick = { controller.selectPrimaryDestination(PrimaryDestination.Agents) },
                mainContent = {
                    Icon(
                        painter = painterResource(R.drawable.ic_spacepro_agents),
                        contentDescription = stringResource(R.string.spacepro_nav_agents),
                        tint = LocalContentColor.current,
                    )
                },
                badge = if (state.needsYouCount > 0) {
                    { NumberBadge(number = state.needsYouCount) }
                } else null,
                supportContent = { Text(text = stringResource(R.string.spacepro_nav_agents), style = spatialMetaStyle()) },
            )
        }

        // Attached companion Subwindow (right side, 360dp, native Cloud Crystal Material.Regular).
        if (state.subwindowMode != SubwindowMode.None) {
            Subwindow(
                followViewpoints = setOf(ViewPoint.Front, ViewPoint.Right),
                placement = SubwindowPlacement.Right,
            ) {
                CompanionSubwindowContent(
                    state = state,
                    mode = state.subwindowMode,
                    onClose = controller::closeSubwindow,
                    onSwitchTab = controller::switchSubwindowTab,
                    onPopOutAgent = { key -> controller.popOutAgentWindow(context, key) },
                    onSendTerminalKeys = controller::sendTerminalKeys,
                    onTerminalViewport = controller::setTerminalViewport,
                    onTerminalPanelGone = controller::releaseTerminalViewport,
                    onUpdateDraft = controller::updateDraft,
                    onSendMessage = controller::sendMessage,
                    onToggleToolGroup = controller::toggleToolGroupExpanded,
                    onMarkPlanRead = controller::markPlanReviewed,
                    onResolveInteraction = controller::resolveInteraction,
                    onLaunchSystemQr = {
                        if (!PicoOsHooks.launchPicoSystemQrCenter(context)) {
                            QrPairingScanActivity.launch(context)
                        }
                    },
                    onOpenVoiceOrb = { PicoOsHooks.openVoiceOrbWindow(context) },
                )
            }
        }

        // Single compact bottom pill ornament: Needs You primary capsule + concise 60dp spatial tools.
        NeedsYouSpatialToolbar(
            state = state,
            followPoints = followPoints,
            onReviewNext = controller::reviewNextNeedsYou,
            onScanQr = { QrPairingScanActivity.launch(context) },
            onOpenRemoteScreen = {
                val target = state.machines.firstOrNull { it.online } ?: state.machines.firstOrNull()
                if (target != null) controller.openRemoteScreenWindow(context, target)
            },
            onOpenVoiceOrb = { PicoOsHooks.openVoiceOrbWindow(context) },
        )
    }
}

@Composable
private fun CockpitContextPane(
    state: SpatialUiState,
    controller: SpatialAppController,
    onOpenRemoteScreen: (persona.core.contracts.Machine) -> Unit,
) {
    Column(
        modifier = Modifier
            .fillMaxHeight()
            .width(308.dp)
            .padding(start = SpatialTokens.CardInset, top = SpatialTokens.CardInset, bottom = SpatialTokens.CardInset)
            .clip(RoundedCornerShape(SpatialTokens.CardRadius))
            .background(SpatialAccents.NeutralSurface)
            .padding(SpatialTokens.GapMin),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 8.dp, vertical = 4.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Text(
                text = stringResource(R.string.spacepro_app_name),
                style = spatialTitleStyle(),
                color = PicoTheme.colorScheme.labelPrimary,
                maxLines = 1,
            )
            val badgeRes = when (val mode = state.workspaceMode) {
                WorkspaceMode.Unpaired -> R.string.spacepro_offline_badge
                WorkspaceMode.Demo -> R.string.spacepro_demo_badge
                is WorkspaceMode.Live -> when (mode.connectionState) {
                    ConnectionState.Online -> R.string.spacepro_live_badge
                    ConnectionState.Connecting -> R.string.spacepro_connecting_badge
                    else -> R.string.spacepro_offline_badge
                }
            }
            Text(
                text = stringResource(badgeRes),
                style = spatialMetaStyle(),
                color = when (state.workspaceMode) {
                    WorkspaceMode.Demo -> SpatialAccents.UnreadBlue
                    is WorkspaceMode.Live -> SpatialAccents.WorkingGreen
                    WorkspaceMode.Unpaired -> PicoTheme.colorScheme.labelTertiary
                },
                maxLines = 1,
            )
        }

        Column(
            modifier = Modifier.weight(1f).fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            if (state.primaryDestination == PrimaryDestination.Assistant) {
                val sessions = state.assistantSessions
                if (sessions.isNotEmpty()) {
                    Text(
                        text = stringResource(R.string.spacepro_recent_chats),
                        style = spatialMetaStyle(),
                        color = PicoTheme.colorScheme.labelSecondary,
                        modifier = Modifier.padding(horizontal = 8.dp),
                    )
                    Column(verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                        sessions.take(8).forEach { session ->
                            val isMain = session.sessionId == state.mainAssistantSessionId
                            val title = if (isMain) stringResource(R.string.spacepro_main_chat) else session.displayTitle
                            ContextPaneRow(
                                label = title,
                                selected = !state.settingsOpen && state.activeAssistantSession?.key == session.key,
                                leading = {
                                    Icon(
                                        painter = painterResource(R.drawable.ic_spacepro_assistant),
                                        contentDescription = null,
                                        modifier = Modifier.size(22.dp),
                                    )
                                },
                                onClick = { controller.selectAssistantSession(session.key) },
                            )
                        }
                    }
                }
            } else {
                Text(
                    text = stringResource(R.string.spacepro_computers_heading),
                    style = spatialMetaStyle(),
                    color = PicoTheme.colorScheme.labelSecondary,
                    modifier = Modifier.padding(horizontal = 8.dp),
                )
                Column(verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                    ContextPaneRow(
                        label = stringResource(R.string.spacepro_all_computers),
                        selected = !state.settingsOpen && state.selectedMachineFilterId == null,
                        onClick = { controller.selectMachineFilter(null) },
                    )
                    state.machines.forEach { machine ->
                        ContextPaneRow(
                            label = machine.displayName,
                            selected = !state.settingsOpen && state.selectedMachineFilterId == machine.id,
                            leading = {
                                Box(
                                    modifier = Modifier
                                        .size(10.dp)
                                        .clip(CircleShape)
                                        .background(
                                            if (machine.online) SpatialAccents.WorkingGreen
                                            else PicoTheme.colorScheme.labelQuaternary,
                                        ),
                                )
                            },
                            trailing = {
                                IconButton(
                                    onClick = { onOpenRemoteScreen(machine) },
                                    modifier = Modifier.spatialIconTarget(),
                                ) {
                                    Icon(
                                        painter = painterResource(R.drawable.ic_spacepro_screen),
                                        contentDescription = stringResource(R.string.spacepro_open_remote_screen),
                                        modifier = Modifier.size(22.dp),
                                    )
                                }
                            },
                            onClick = { controller.selectMachineFilter(machine.id) },
                        )
                    }
                }
            }
        }

        ContextPaneRow(
            label = stringResource(R.string.spacepro_nav_settings),
            selected = state.settingsOpen,
            leading = {
                Icon(
                    painter = painterResource(R.drawable.ic_spacepro_settings),
                    contentDescription = null,
                    modifier = Modifier.size(22.dp),
                )
            },
            onClick = { controller.openSettings(SettingsSection.Connection) },
        )
    }
}

@Composable
private fun ContextPaneRow(
    label: String,
    selected: Boolean,
    leading: (@Composable () -> Unit)? = null,
    trailing: (@Composable () -> Unit)? = null,
    onClick: () -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .defaultMinSize(minHeight = SpatialTokens.HitMin)
            .clip(RoundedCornerShape(SpatialTokens.ControlRadius))
            .background(if (selected) PicoTheme.colorScheme.fillSecondary else SpatialAccents.NeutralSurface)
            .spatialHoverEffect()
            .clickable(role = Role.Button, onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        leading?.invoke()
        Text(
            text = label,
            style = spatialBodyStyle(),
            color = PicoTheme.colorScheme.labelPrimary,
            maxLines = 1,
            modifier = Modifier.weight(1f),
        )
        trailing?.invoke()
    }
}

@Composable
private fun CockpitTitleBar(
    state: SpatialUiState,
    onCloseSettings: () -> Unit,
    onExitDemo: () -> Unit,
) {
    val titleText = when {
        state.settingsOpen -> stringResource(R.string.spacepro_nav_settings)
        state.primaryDestination == PrimaryDestination.Assistant -> {
            val active = state.activeAssistantSession
            if (active == null || active.sessionId == state.mainAssistantSessionId) {
                stringResource(R.string.spacepro_main_chat)
            } else {
                active.displayTitle
            }
        }
        else -> stringResource(R.string.spacepro_nav_agents)
    }

    TitleBar(
        title = {
            Text(
                text = titleText,
                style = spatialTitleStyle(),
                color = PicoTheme.colorScheme.labelPrimary,
                maxLines = 1,
            )
        },
        leadingActions = if (state.settingsOpen) {
            {
                IconButton(onClick = onCloseSettings, modifier = Modifier.spatialIconTarget()) {
                    Icon(
                        painter = painterResource(R.drawable.ic_spacepro_close),
                        contentDescription = stringResource(R.string.spacepro_close),
                        modifier = Modifier.size(22.dp),
                    )
                }
            }
        } else null,
        trailingActions = if (state.workspaceMode == WorkspaceMode.Demo) {
            {
                Button(
                    onClick = onExitDemo,
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                ) {
                    Text(text = stringResource(R.string.spacepro_exit_demo), style = spatialBodyStyle(), maxLines = 1)
                }
            }
        } else null,
    )
}

@Composable
private fun NoticeStrip(notice: String, onDismiss: () -> Unit) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 24.dp, vertical = 6.dp)
            .clip(RoundedCornerShape(SpatialTokens.CardRadius))
            .background(SpatialAccents.NeutralSurface)
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        Text(
            text = notice,
            style = spatialBodyStyle(),
            color = PicoTheme.colorScheme.labelSecondary,
            modifier = Modifier.weight(1f),
            maxLines = 2,
        )
        IconButton(onClick = onDismiss, modifier = Modifier.spatialIconTarget()) {
            Icon(
                painter = painterResource(R.drawable.ic_spacepro_close),
                contentDescription = stringResource(R.string.spacepro_close),
                modifier = Modifier.size(22.dp),
            )
        }
    }
}

/**
 * Single compact bottom pill ornament (CE-012 / CE-013):
 * one calm Needs You capsule (never duplicated side-by-side) paired with concise 60dp spatial tools.
 */
@Composable
private fun NeedsYouSpatialToolbar(
    state: SpatialUiState,
    followPoints: Set<ViewPoint>,
    onReviewNext: () -> Unit,
    onScanQr: () -> Unit,
    onOpenRemoteScreen: () -> Unit,
    onOpenVoiceOrb: () -> Unit,
) {
    val count = state.needsYouCount
    Toolbar(
        followViewpoints = followPoints,
        contentConfiguration = ToolbarDefaults.contentConfiguration(),
        supportingConfiguration = ToolbarDefaults.supportingConfiguration(),
        content = {
            Button(
                onClick = onReviewNext,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialHitTarget(),
                colors = ButtonDefaults.buttonColors(
                    containerColor = if (count > 0) SpatialAccents.AttentionAmberContainer else SpatialAccents.WorkingGreenContainer,
                    contentColor = if (count > 0) SpatialAccents.AttentionAmber else SpatialAccents.WorkingGreen,
                ),
                leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_bell) },
            ) {
                Text(
                    text = if (count > 0) {
                        stringResource(R.string.spacepro_needs_you_capsule, count)
                    } else {
                        stringResource(R.string.spacepro_needs_you_caught_up)
                    },
                    style = spatialBodyStyle(),
                    maxLines = 1,
                )
            }
        },
        supportingContent = {
            Row(
                horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                IconButton(onClick = onOpenVoiceOrb, modifier = Modifier.spatialIconTarget()) {
                    Icon(
                        painter = painterResource(R.drawable.ic_spacepro_voice),
                        contentDescription = stringResource(R.string.spacepro_voice_orb_title),
                        modifier = Modifier.size(24.dp),
                    )
                }
                if (state.machines.isNotEmpty()) {
                    IconButton(onClick = onOpenRemoteScreen, modifier = Modifier.spatialIconTarget()) {
                        Icon(
                            painter = painterResource(R.drawable.ic_spacepro_screen),
                            contentDescription = stringResource(R.string.spacepro_open_remote_screen),
                            modifier = Modifier.size(24.dp),
                        )
                    }
                }
                IconButton(onClick = onScanQr, modifier = Modifier.spatialIconTarget()) {
                    Icon(
                        painter = painterResource(R.drawable.ic_spacepro_qr),
                        contentDescription = stringResource(R.string.spacepro_scan_qr_button),
                        modifier = Modifier.size(24.dp),
                    )
                }
            }
        },
    )
}
