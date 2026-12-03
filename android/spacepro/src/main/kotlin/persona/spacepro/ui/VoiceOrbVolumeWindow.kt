package persona.spacepro.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Icon
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import persona.spacepro.R
import persona.spacepro.state.SpatialAppController
import persona.spacepro.voice.VoiceOrbState

/**
 * Volumetric Spatial Voice Orb container (`Form.Volumetric`, `persona_voice_orb_window`).
 * Provides a compact floating voice-command orb and quick 1-tap hands-free prompts linked to Persona Assistant.
 */
@Composable
fun VoiceOrbVolumeWindow(
    controller: SpatialAppController,
    modifier: Modifier = Modifier,
) {
    val state by controller.state.collectAsState()
    val context = LocalContext.current
    DisposableEffect(controller) {
        onDispose { controller.cancelVoice(context) }
    }
    val statusPrompt = stringResource(R.string.spacepro_voice_prompt_status)
    val summaryPrompt = stringResource(R.string.spacepro_voice_prompt_summary)

    Box(
        modifier = modifier
            .fillMaxSize()
            .padding(24.dp),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            modifier = Modifier
                .clip(RoundedCornerShape(SpatialTokens.WindowRadius))
                .background(SpatialAccents.NeutralSurface)
                .padding(24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            Box(
                modifier = Modifier
                    .size(72.dp)
                    .clip(CircleShape)
                    .background(
                        if (state.voiceListening) SpatialAccents.AttentionAmberContainer
                        else SpatialAccents.UserBubbleSurface,
                    ),
                contentAlignment = Alignment.Center,
            ) {
                Icon(
                    painter = painterResource(R.drawable.ic_spacepro_voice),
                    contentDescription = stringResource(R.string.spacepro_voice_orb_title),
                    modifier = Modifier.size(32.dp),
                    tint = if (state.voiceListening) SpatialAccents.AttentionAmber else PicoTheme.colorScheme.labelPrimary,
                )
            }

            Text(
                text = stringResource(R.string.spacepro_voice_orb_title),
                style = spatialTitleStyle(),
                color = PicoTheme.colorScheme.labelPrimary,
            )
            val orb = state.voiceOrb
            val status = when (orb) {
                VoiceOrbState.Starting -> stringResource(R.string.spacepro_voice_orb_partial_hint)
                is VoiceOrbState.Listening -> orb.partial.ifBlank { stringResource(R.string.spacepro_voice_orb_partial_hint) }
                is VoiceOrbState.Dispatching -> orb.text
                is VoiceOrbState.Unavailable -> stringResource(
                    when (orb.reason) {
                        VoiceOrbState.Reason.Permission -> R.string.spacepro_voice_orb_permission_denied
                        VoiceOrbState.Reason.NotConnected -> R.string.spacepro_voice_orb_not_connected
                        VoiceOrbState.Reason.Recognizer -> R.string.spacepro_voice_orb_unavailable
                    },
                )
                is VoiceOrbState.Error -> stringResource(R.string.spacepro_voice_orb_error)
                VoiceOrbState.Idle -> stringResource(R.string.spacepro_voice_orb_subtitle)
            }
            Text(
                text = status,
                style = spatialMetaStyle(),
                color = if (orb is VoiceOrbState.Unavailable || orb is VoiceOrbState.Error) {
                    SpatialAccents.AttentionAmber
                } else {
                    PicoTheme.colorScheme.labelSecondary
                },
                maxLines = 3,
            )

            // Single primary filled CTA for the Voice Orb volume (CE-010/CE-014)
            Button(
                onClick = { controller.toggleVoiceListening(context) },
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialHitTarget(),
                colors = ButtonDefaults.buttonColors(
                    containerColor = if (state.voiceListening) SpatialAccents.AttentionAmber else PicoTheme.colorScheme.fillPrimary,
                    contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                ),
            ) {
                Text(
                    text = stringResource(
                        if (state.voiceListening) R.string.spacepro_voice_orb_stop
                        else R.string.spacepro_voice_orb_listen,
                    ),
                    style = spatialBodyStyle(),
                    maxLines = 1,
                )
            }

            Row(horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                Button(
                    onClick = { controller.dispatchQuickVoicePrompt(context, statusPrompt) },
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                ) {
                    Text(text = stringResource(R.string.spacepro_state_needs_you), style = spatialMetaStyle(), maxLines = 1)
                }
                Button(
                    onClick = { controller.dispatchQuickVoicePrompt(context, summaryPrompt) },
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                ) {
                    Text(text = stringResource(R.string.spacepro_nav_agents), style = spatialMetaStyle(), maxLines = 1)
                }
            }
        }
    }
}
