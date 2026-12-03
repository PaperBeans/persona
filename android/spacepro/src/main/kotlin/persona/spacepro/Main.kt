package persona.spacepro

import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.foundation.dsl.DefaultWindowContainer
import com.pico.spatial.ui.foundation.dsl.Form
import com.pico.spatial.ui.foundation.dsl.SpatialAppScope
import com.pico.spatial.ui.foundation.dsl.WindowContainer
import com.pico.spatial.ui.foundation.dsl.WindowContainerSize
import com.pico.spatial.ui.foundation.dsl.WorldScale
import com.pico.spatial.ui.platform.resize.ContainerResizeType
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.state.SpatialAppController
import persona.spacepro.ui.DetachedAgentWindow
import persona.spacepro.ui.MainCockpitWindow
import persona.spacepro.ui.RemoteScreenWindow
import persona.spacepro.ui.VoiceOrbVolumeWindow

const val MAIN_WINDOW_ID = "persona_main_window"
const val AGENT_WINDOW_ID = "persona_agent_window"
const val REMOTE_SCREEN_WINDOW_ID = "persona_remote_screen_window"
const val VOICE_ORB_WINDOW_ID = "persona_voice_orb_window"

/**
 * Multi-container Spatial Compose entry point for Persona on PICO Space Pro (PICO OS 6 / BOM 6.3.4).
 */
fun personaSpatialApp(scope: SpatialAppScope) = with(scope) {
    val controller = SpatialAppController.shared

    DefaultWindowContainer {
        PicoTheme {
            MainCockpitWindow(
                controller = controller,
                modifier = Modifier.windowConstraints(minWidth = 1080.dp, minHeight = 680.dp),
            )
        }
    }

    WindowContainer(
        id = AGENT_WINDOW_ID,
        resizeType = ContainerResizeType.ContentSize,
        defaultSize = WindowContainerSize(width = 960.dp, height = 680.dp),
        form = Form.Planar,
        worldScale = WorldScale.Dynamic,
        enableMaterialBackground = true,
    ) {
        val windowMachineId = bundle?.getString(PicoOsHooks.EXTRA_MACHINE_ID)
        val windowSessionId = bundle?.getString(PicoOsHooks.EXTRA_SESSION_ID)
        PicoTheme {
            DetachedAgentWindow(
                controller = controller,
                bundleMachineId = windowMachineId,
                bundleSessionId = windowSessionId,
                modifier = Modifier.windowConstraints(minWidth = 840.dp, minHeight = 560.dp),
            )
        }
    }

    WindowContainer(
        id = REMOTE_SCREEN_WINDOW_ID,
        resizeType = ContainerResizeType.ContentSize,
        defaultSize = WindowContainerSize(width = 1120.dp, height = 700.dp),
        form = Form.Planar,
        worldScale = WorldScale.Dynamic,
        enableMaterialBackground = true,
    ) {
        val boundMachineId = bundle?.getString(PicoOsHooks.EXTRA_MACHINE_ID)?.takeIf(String::isNotBlank)
        PicoTheme {
            RemoteScreenWindow(
                controller = controller,
                boundMachineId = boundMachineId,
                modifier = Modifier.windowConstraints(minWidth = 880.dp, minHeight = 540.dp),
            )
        }
    }

    WindowContainer(
        id = VOICE_ORB_WINDOW_ID,
        resizeType = ContainerResizeType.ContentSize,
        defaultSize = WindowContainerSize(width = 520.dp, height = 420.dp, depth = 360.dp),
        form = Form.Volumetric,
        worldScale = WorldScale.Fixed,
        enableMaterialBackground = false,
    ) {
        PicoTheme {
            VoiceOrbVolumeWindow(
                controller = controller,
                modifier = Modifier.windowConstraints(width = 520.dp, height = 420.dp, depth = 360.dp),
            )
        }
    }
}
