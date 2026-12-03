package persona.spacepro.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Divider
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.TitleBar
import persona.core.contracts.SessionKey
import persona.spacepro.R
import persona.spacepro.state.DetachedWindowBinding
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.TerminalPanelRole

/**
 * Independent pop-out spatial WindowContainer (`persona_agent_window`) for a single live Agent:
 * pairs the agent conversation + approval deck on the left with its live VT terminal on the right.
 */
@Composable
fun DetachedAgentWindow(
    controller: SpatialAppController,
    bundleMachineId: String?,
    bundleSessionId: String?,
    modifier: Modifier = Modifier,
) {
    val state by controller.state.collectAsState()
    // Resolved once per window: later pop-outs or selection changes must never retarget this window (#21529).
    val binding = remember(bundleMachineId, bundleSessionId) {
        DetachedWindowBinding.resolve(bundleMachineId, bundleSessionId, controller.state.value.poppedAgentWindowKey)
    }
    val targetKey: SessionKey? = binding.key
    val session = targetKey?.let { key -> state.sessions.firstOrNull { it.key == key } }

    DisposableEffect(targetKey) {
        if (targetKey != null) {
            controller.attachDetachedAgentWindow(targetKey)
        }
        onDispose {
            if (targetKey != null) {
                controller.detachAgentWindow(targetKey)
            }
        }
    }

    Column(modifier = modifier.fillMaxSize()) {
        TitleBar(
            title = {
                Text(
                    text = session?.displayTitle ?: stringResource(R.string.spacepro_nav_agents),
                    style = spatialTitleStyle(),
                    maxLines = 1,
                )
            },
            trailingActions = {
                session?.let { s ->
                    Text(
                        text = stringResource(agentStateLabelRes(s.foldedState)),
                        style = spatialMetaStyle(),
                        color = agentStateColor(s.foldedState),
                        maxLines = 1,
                    )
                }
            },
        )

        if (session == null) {
            Box(modifier = Modifier.weight(1f).fillMaxWidth().padding(32.dp)) {
                Text(
                    text = stringResource(
                        if (binding is DetachedWindowBinding.Binding.Unbound) R.string.spacepro_detached_window_unbound
                        else R.string.spacepro_no_agents,
                    ),
                    style = spatialBodyStyle(),
                    color = PicoTheme.colorScheme.labelSecondary,
                )
            }
            return
        }

        val pendingForSession = state.actionableInteractions.filter { it.sessionKey == session.key }
        Row(
            modifier = Modifier.weight(1f).fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            Column(modifier = Modifier.weight(1f).fillMaxHeight()) {
                if (pendingForSession.isNotEmpty()) {
                    Box(modifier = Modifier.weight(0.45f).fillMaxWidth()) {
                        PendingApprovalList(
                            interactions = pendingForSession,
                            reviewedPlanIds = state.reviewedPlanIds,
                            onMarkPlanRead = controller::markPlanReviewed,
                            onResolve = controller::resolveInteraction,
                            onQuickReply = controller::sendMessage,
                        )
                    }
                    Divider(modifier = Modifier.fillMaxWidth())
                }
                Box(modifier = Modifier.weight(1f).fillMaxWidth()) {
                    ConversationPane(
                        session = session,
                        state = state,
                        composerPlaceholder = stringResource(R.string.spacepro_agent_composer_placeholder),
                        onUpdateDraft = controller::updateDraft,
                        onSendMessage = controller::sendMessage,
                        onToggleToolGroup = controller::toggleToolGroupExpanded,
                    )
                }
            }

            Box(modifier = Modifier.weight(0.95f).fillMaxHeight()) {
                LiveTerminalPanel(
                    sessionKey = session.key,
                    role = TerminalPanelRole.Detached,
                    state = state,
                    onSendTerminalKeys = controller::sendTerminalKeys,
                    onTerminalViewport = controller::setTerminalViewport,
                    onTerminalPanelGone = controller::releaseTerminalViewport,
                )
            }
        }
    }
}
