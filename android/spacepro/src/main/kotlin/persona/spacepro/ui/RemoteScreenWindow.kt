package persona.spacepro.ui

import android.annotation.SuppressLint
import android.net.http.SslError
import android.webkit.SslErrorHandler
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.TitleBar
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import persona.spacepro.R
import persona.spacepro.remote.RfbProtocol
import persona.spacepro.state.RemoteScreenTarget
import persona.spacepro.state.SpatialAppController

private enum class PinPreflightState {
    Checking,
    Verified,
    Failed,
}

/**
 * Independent floating spatial Remote Screen / VNC WindowContainer (`persona_remote_screen_window`).
 * Renders live hub-relayed `/screen/<machine>` streams (with SPKI pin verification before loading `#token=`)
 * or a clearly scoped offline Demo spatial display preview.
 */
@Composable
fun RemoteScreenWindow(
    controller: SpatialAppController,
    boundMachineId: String? = null,
    modifier: Modifier = Modifier,
) {
    val state by controller.state.collectAsState()
    // Keep boundMachineId strict so switching hubs never retargets machine A's window to machine B.
    val target = if (boundMachineId != null) {
        state.remoteScreenTargetFor(boundMachineId)
    } else {
        state.remoteScreenTarget
    }
    // A bound window whose machine has not reached this client yet (cold-start deep link, reconnect) waits for it;
    // once the hub has listed its computers and this one is not among them, it says so instead of waiting forever.
    val waitingForMachine = target == null && boundMachineId != null &&
        state.remoteScreenCredentials != null && state.machines.isEmpty()
    val unknownMachine = target == null && boundMachineId != null &&
        state.remoteScreenCredentials != null && state.machines.isNotEmpty()
    var reloadNonce by remember { mutableIntStateOf(0) }

    Column(
        modifier = modifier.fillMaxSize(),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        TitleBar(
            title = {
                Text(
                    text = if (target != null) {
                        stringResource(R.string.spacepro_remote_screen_title, target.machineName)
                    } else {
                        stringResource(R.string.spacepro_open_remote_screen)
                    },
                    style = spatialTitleStyle(),
                    maxLines = 1,
                )
            },
            trailingActions = {
                if (target != null) {
                    Row(horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                        Button(
                            onClick = { controller.toggleRemoteScreenViewOnly(target.machineId) },
                            size = ButtonDefaults.Regular,
                            modifier = Modifier.spatialHitTarget(),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = if (target.viewOnly) PicoTheme.colorScheme.fillSecondary else PicoTheme.colorScheme.fillPrimary,
                                contentColor = if (target.viewOnly) PicoTheme.colorScheme.labelPrimary else PicoTheme.colorScheme.labelPrimaryLight,
                            ),
                        ) {
                            Text(
                                text = stringResource(
                                    if (target.viewOnly) R.string.spacepro_remote_screen_view_only
                                    else R.string.spacepro_remote_screen_control,
                                ),
                                style = spatialBodyStyle(),
                                maxLines = 1,
                            )
                        }
                        if (!target.demoMode) {
                            Button(
                                onClick = { reloadNonce++ },
                                size = ButtonDefaults.Regular,
                                modifier = Modifier.spatialHitTarget(),
                            ) {
                                Text(text = stringResource(R.string.spacepro_remote_screen_reconnect), style = spatialBodyStyle(), maxLines = 1)
                            }
                        }
                    }
                }
            },
        )

        if (target == null) {
            Box(modifier = Modifier.weight(1f).fillMaxWidth().padding(32.dp), contentAlignment = Alignment.Center) {
                Text(
                    text = stringResource(
                        when {
                            waitingForMachine -> R.string.spacepro_remote_screen_waiting_machine
                            unknownMachine -> R.string.spacepro_remote_screen_unknown_machine
                            else -> R.string.spacepro_remote_screen_empty
                        },
                    ),
                    style = spatialBodyStyle(),
                    color = PicoTheme.colorScheme.labelSecondary,
                )
            }
            return
        }

        Box(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .padding(start = 24.dp, end = 24.dp, bottom = 24.dp),
        ) {
            val hubUrl = target.hubUrl
            val bearer = target.bearerToken
            if (!target.demoMode && !hubUrl.isNullOrBlank() && !bearer.isNullOrBlank()) {
                val allowedUrl = RfbProtocol.isAllowedHubScreenUrl(hubUrl)
                val expectedPin = target.hubFingerprint?.takeIf(String::isNotBlank)
                val requiresSpkiPreflight = allowedUrl &&
                    !target.systemTrusted &&
                    expectedPin != null &&
                    hubUrl.startsWith("https://", ignoreCase = true)

                var pinState by remember(hubUrl, expectedPin, target.systemTrusted, reloadNonce) {
                    mutableStateOf(
                        when {
                            !allowedUrl -> PinPreflightState.Failed
                            requiresSpkiPreflight -> PinPreflightState.Checking
                            else -> PinPreflightState.Verified
                        },
                    )
                }

                LaunchedEffect(hubUrl, expectedPin, target.systemTrusted, reloadNonce) {
                    if (!allowedUrl) {
                        pinState = PinPreflightState.Failed
                        return@LaunchedEffect
                    }
                    if (!requiresSpkiPreflight || expectedPin == null) {
                        pinState = PinPreflightState.Verified
                        return@LaunchedEffect
                    }
                    pinState = PinPreflightState.Checking
                    val ok = withContext(Dispatchers.IO) {
                        RfbProtocol.verifyPinnedHubTls(hubUrl, expectedPin)
                    }
                    pinState = if (ok) PinPreflightState.Verified else PinPreflightState.Failed
                }

                when (pinState) {
                    PinPreflightState.Checking -> Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .clip(RoundedCornerShape(SpatialTokens.CardRadius))
                            .background(SpatialAccents.NeutralSurface)
                            .padding(24.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = stringResource(R.string.spacepro_connecting_badge),
                            style = spatialBodyStyle(),
                            color = PicoTheme.colorScheme.labelSecondary,
                        )
                    }

                    PinPreflightState.Failed -> Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .clip(RoundedCornerShape(SpatialTokens.CardRadius))
                            .background(SpatialAccents.DangerContainer)
                            .padding(24.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            text = stringResource(R.string.spacepro_remote_screen_pin_failed),
                            style = spatialBodyStyle(),
                            color = SpatialAccents.DangerRed,
                        )
                    }

                    PinPreflightState.Verified -> {
                        val streamUrl = remember(hubUrl, target.machineId, target.machineName, bearer) {
                            RfbProtocol.buildHubScreenUrl(
                                hubBaseUrl = hubUrl,
                                machineId = target.machineId,
                                machineName = target.machineName,
                                token = bearer,
                            )
                        }
                        HubRemoteScreenWebView(
                            allowedHubUrl = hubUrl,
                            streamUrl = streamUrl,
                            viewOnly = target.viewOnly,
                            hubFingerprint = expectedPin,
                            reloadNonce = reloadNonce,
                            modifier = Modifier.fillMaxSize(),
                        )
                    }
                }
            } else {
                DemoRemoteScreenCanvas(target = target)
            }
        }
    }
}

@SuppressLint("SetJavaScriptEnabled")
@Composable
private fun HubRemoteScreenWebView(
    allowedHubUrl: String,
    streamUrl: String,
    viewOnly: Boolean,
    hubFingerprint: String?,
    reloadNonce: Int,
    modifier: Modifier = Modifier,
) {
    val loadKey = "$streamUrl::$reloadNonce"
    AndroidView(
        modifier = modifier.clip(RoundedCornerShape(SpatialTokens.CardRadius)),
        factory = { context ->
            WebView(context).apply {
                settings.javaScriptEnabled = true
                settings.domStorageEnabled = true
                settings.mediaPlaybackRequiresUserGesture = false
                webViewClient = createPinnedHubWebViewClient(
                    allowedHubUrl = allowedHubUrl,
                    hubFingerprint = hubFingerprint,
                    initialViewOnly = viewOnly,
                )
                tag = loadKey
                loadUrl(streamUrl)
            }
        },
        update = { webView ->
            webView.webViewClient = createPinnedHubWebViewClient(
                allowedHubUrl = allowedHubUrl,
                hubFingerprint = hubFingerprint,
                initialViewOnly = viewOnly,
            )
            if (webView.tag != loadKey) {
                webView.tag = loadKey
                webView.loadUrl(streamUrl)
            } else {
                webView.evaluateJavascript(
                    "window.personaScreen && window.personaScreen.setControl(${!viewOnly});",
                    null,
                )
            }
        },
        onRelease = { webView ->
            webView.stopLoading()
            webView.loadUrl("about:blank")
            webView.destroy()
        },
    )
}

private fun createPinnedHubWebViewClient(
    allowedHubUrl: String,
    hubFingerprint: String?,
    initialViewOnly: Boolean,
): WebViewClient = object : WebViewClient() {
    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
        val targetUrl = request.url?.toString()
        // Block cross-origin navigations or redirects so `#token=` never escapes the paired hub origin.
        return !RfbProtocol.isSameHubOrigin(targetUrl, allowedHubUrl)
    }

    override fun onPageFinished(view: WebView, url: String?) {
        super.onPageFinished(view, url)
        view.evaluateJavascript(
            "window.personaScreen && window.personaScreen.setControl(${!initialViewOnly});",
            null,
        )
    }

    override fun onReceivedSslError(view: WebView, handler: SslErrorHandler, error: SslError) {
        val cert = error.certificate?.x509Certificate
        val pinned = cert != null && RfbProtocol.matchesSpkiFingerprint(cert.publicKey.encoded, hubFingerprint)
        if (pinned) {
            handler.proceed()
        } else {
            handler.cancel()
        }
    }
}

@Composable
private fun DemoRemoteScreenCanvas(
    target: RemoteScreenTarget,
) {
    Column(
        modifier = Modifier
            .fillMaxSize()
            .clip(RoundedCornerShape(SpatialTokens.WindowRadius))
            .background(SpatialAccents.TerminalSurface)
            .padding(SpatialTokens.CardInset),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        // Concentric inner viewport: WindowRadius (28dp) - CardInset (12dp) = CardRadius (16dp).
        Column(
            modifier = Modifier
                .weight(1f)
                .fillMaxWidth()
                .clip(RoundedCornerShape(SpatialTokens.CardRadius))
                .background(SpatialAccents.NeutralSurface)
                .padding(20.dp),
            verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            Text(
                text = target.machineName,
                style = spatialSubtitleStyle(),
                color = SpatialAccents.TerminalPrompt,
            )
            Text(
                text = stringResource(R.string.spacepro_remote_screen_demo_note),
                style = spatialBodyStyle(),
                color = SpatialAccents.TerminalText,
            )
            Text(
                text = RfbProtocol.CLIENT_VERSION_3_8.trim(),
                style = spatialMetaStyle().copy(fontFamily = FontFamily.Monospace),
                color = SpatialAccents.WorkingGreen,
            )
            Text(
                text = stringResource(
                    if (target.viewOnly) R.string.spacepro_remote_screen_view_only
                    else R.string.spacepro_remote_screen_control,
                ),
                style = spatialMetaStyle(),
                color = SpatialAccents.UnreadBlue,
            )
        }
    }
}
