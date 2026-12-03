# PICO Space Pro Spatial Client (PICO OS 6)

Persona supports PICO Space Pro (PICO OS 6 / Android 16 / B3110) through two coordinated tracks that connect to the same hub (`docs/protocol/protocol.md`) and share the same product rules (`docs/SUPER_RULES.md`):

1. **Native Spatial APK (`android/spacepro`)**: Kotlin + Jetpack Spatial Compose (PICO Spatial BOM `6.3.4`), `compileSdk = 35`, `targetSdk = 35`, `arm64-v8a`, 16 KB ELF page alignment (`0x4000`), layered 3D launcher icon (`PXRC-Package-R1001`), and `android/spacepro/vibelab.yaml` publishing config.
2. **WebSpatial React 2.0 (`web/`)**: Progressive spatial upgrade powered by `@webspatial/react-sdk@2.0.0` and `@webspatial/core-sdk@2.0.0` for PICO OS 6 Chromium M138 (`WebRouterActivity`), with zero static SDK weight on 2D browsers and automatic graceful fallback.

## Product positioning and spatial UX

Both tracks preserve Persona's highest-priority product rules and follow PICO OS 6 spatial design guidelines (Cloud Crystal adaptive materials, ~1.75 m reading comfort, avoiding nested glass panels and hover noise):

- **Two primary destinations (Super Rule 3)**: **Assistant** (everyday personal SuperAgent chat in plain language) and **Agents** (multi-computer coding sessions and live terminals). Settings opens from the sidebar, never as a third primary tab.
- **Everyday-first Assistant (Super Rule 4)**: Assistant stays free of developer chrome; specialist controls (live terminal, detached agent window, remote desktop) appear in **Agents** and machine views.
- **Collapsed tool execution (Super Rule 2)**: Thinking steps, tool calls, and tool outputs fold into a single expandable summary row by default.
- **Immediate local feedback (Super Rule 5)**: Sent messages appear immediately with a `Processing` badge until hub delivery completes; failed sends restore editable drafts.
- **Spatial ergonomics & calm Cloud Crystal craft**:
  - `>= 60 dp/px` interactive hit targets (`SpatialTokens.HitMin` / `--sp-hit-min`) and `>= 16 dp/px` spacing (`SpatialTokens.GapMin` / `--sp-gap-min`) for eye-gaze + pinch comfort at ~1.75 m.
  - `>= 24 dp/px` separation between destructive `Deny`/`Disconnect` and `Allow`/`Approve` (`SpatialTokens.DestructiveGap` / `--sp-destructive-gap`) so gaze-pinch errors cannot trigger accidental approvals.
  - Single-layer Cloud Crystal glass (`baseplate_visibility: "hidden"`), concentric corner radii (`28 dp/px` window outer − `12 dp/px` inset = `16 dp/px` card), `>= 17 sp/px` Medium+ body typography, max 1 primary filled CTA per panel, zero dual stacked headers, zero `autoFocus` virtual-keyboard ambush in headset mode, and 1-tap voice/approval quick-reply chips.
- **Multi-window spatial cockpit (`android/spacepro`)**:
  - **Main window (`persona_main_window`, `Form.Planar`)**: Viewpoint-following `TabBar` (`Assistant` / `Agents`), 316 dp `SideNavigation` rail (main chat, pinned directions, recent chats, Settings entry), and main conversation or Agents canvas.
  - **Companion `Subwindow` (`SubwindowPlacement.Right`, 360 dp)**: Native single-layer glass panel for inspecting an Agent's live terminal (`ScrollbackGrid`), chat, and pending approvals without leaving the cockpit.
  - **Floating Needs You capsule (`Toolbar`)**: Bottom Z-elevated segmented toolbar surfacing the actionable oldest-first **Needs You** queue (mirror cards and supervisor-held cards excluded) plus quick access to PICO OS 6 hooks.
  - **Detached Agent window (`persona_agent_window`, `Form.Planar`)**: Pop-out `WindowContainer` (960 × 680 dp) launched from any Agent row or subwindow for parallel live terminal + approval monitoring.

### Capabilities extending beyond visionOS

Compared with `docs/apple/vision.md`, PICO OS 6 grants hardware and windowing hooks that `:spacepro` exposes directly:

| Capability | visionOS limitation (`docs/apple/vision.md`) | PICO Space Pro implementation |
| --- | --- | --- |
| Camera QR pairing | Third-party apps cannot access headset cameras for QR scanning | `android/spacepro/src/main/kotlin/persona/spacepro/pairing/QrPairingScanActivity.kt` uses the headset camera (supporting Space Pro macro focus) with ZXing decoding and `persona://pair?...` validation in `android/spacepro/src/main/kotlin/persona/spacepro/pairing/PairingInputParser.kt` |
| Floating remote screen | Sample-buffer PiP is unavailable on visionOS | Independent `WindowContainer` (`persona_remote_screen_window`, 1120 × 700 dp) in `android/spacepro/src/main/kotlin/persona/spacepro/ui/RemoteScreenWindow.kt` with hub `/screen/<machine>` streaming and RFB/VNC framing helpers in `android/spacepro/src/main/kotlin/persona/spacepro/remote/RfbProtocol.kt` |
| System hooks & spatial orb | Limited to App Intents without a volumetric companion orb | `android/spacepro/src/main/kotlin/persona/spacepro/hooks/PicoOsHooks.kt` declares safe navigation and local-demo PICO OS 6 entry functions, reachable today as intent actions and not yet registered as an Android App Functions service (`persona.open_assistant`, `persona.open_agents`, `persona.review_needs_you`, `persona.open_agent_window`, `persona.open_remote_screen`, `persona.start_qr_pairing`, `persona.enter_demo`) and opens the volumetric `VoiceOrbVolumeWindow` (`Form.Volumetric`, 520 × 420 × 360 dp) |
| Offline Demo Mode | Available through shared demo hub | Built-in **No hub? Try the demo** flow powered by `android/core/demo`, showcasing Assistant, Agents, Needs You approvals, interactive demo terminal, and floating windows with zero hub setup |

## Native module architecture (`android/spacepro`)

`:spacepro` reuses Persona's pure-Kotlin and shared core modules instead of duplicating protocol or domain rules:

- Reused modules: `android/core/contracts`, `android/core/domain`, `android/core/hub`, `android/core/demo`, `android/core/terminal`.
- Build wiring:
  - `android/settings.gradle.kts` registers the Volcengine Maven repository scoped strictly to `com.pico.*` artifacts and includes `:spacepro`.
  - `android/build-logic/convention/src/main/kotlin/persona.spatial.compose.gradle.kts` enables the Kotlin Compose compiler plugin without pulling upstream Jetpack Compose UI BOM artifacts.
  - `android/spacepro/build.gradle.kts` pins PICO Spatial BOM `6.3.4` (`com.pico.spatial:bom:6.3.4`), targets `compileSdk = 35` / `minSdk = 35` / `targetSdk = 35` / `arm64-v8a`, sets `jniLibs.useLegacyPackaging = false` for 16 KB page alignment, and excludes upstream `androidx.compose.ui:{ui,ui-graphics,ui-text}` and `androidx.compose.foundation:foundation` per PICO Spatial SDK requirements.
  - `android/spacepro/src/main/AndroidManifest.xml` declares `pico.spatial.windowcontainer.id`, `pico.spatial.windowcontainer.style` (`1` Planar for the launch container; `Form.Volumetric` is configured in `android/spacepro/src/main/kotlin/persona/spacepro/Main.kt`), `pico.spatial.use_experimental_api = 1`, `android:extractNativeLibs="false"`, and `PXRC-Package-R1001` icon arrays (`icon.3d.list` and `icon.sdf.list`).
  - `android/spacepro/src/main/res/values/drawables_3d.xml` binds the 2-layer 1024 × 1024 PNG artwork (`icon_3d_layer_0.png`, `icon_3d_layer_1.png`) and generated SDF maps (`icon_3d_sdf_0.png`, `icon_3d_sdf_1.png`), with `mipmap-xxxhdpi/ic_spatial_launcher.png` as the launcher icon.

## WebSpatial React 2.0 track (`web/`)

The web client in `web/` upgrades progressively when opened inside PICO OS 6's Chromium M138 spatial shell while keeping standard 2D browsers unaffected:

- **Dependencies**: `@webspatial/react-sdk@2.0.0` and `@webspatial/core-sdk@2.0.0` in `web/package.json`.
- **Zero-cost 2D loading**: `web/src/main.tsx` detects spatial runtimes inline and dynamically imports `web/src/views/SpatialBridge.tsx`, which mounts `<SpatialBoot>` and syncs `useSpatialReady()` to `document.documentElement.dataset.spatial` and `html.is-spatial`. Standard 2D browsers never download the WebSpatial SDK chunk.
- **Manifest**: `web/public/manifest.webmanifest` adds `xr_main_scene` (`type: "window"`, `1280 × 780`, `world_scaling: "dynamic"`, `world_alignment: "gravityAligned"`, `baseplate_visibility: "hidden"`).
- **Spatial materials & ergonomics**: `web/src/styles.css` scopes core `--xr-background-material: translucent|thin` and `--xr-back` rules strictly under `:is(html.is-spatial, html[data-spatial="true"])`, while `web/src/views/SpatialBridge.tsx` lazily loads `web/src/views/spatial.css` (`--sp-hit-min: 60px`, `--sp-gap-min: 16px`, `--sp-destructive-gap: 24px`, concentric radii, `rem`-based `>=17px` body scale) and defaults to the collapsed leading vertical rail without hover-peek spam or `autoFocus` keyboard traps.
- **Zero-backend Spatial Cockpit Demo**: Appending `?spatial=1&demo=1` (or selecting **Try Spatial Demo** when unpaired in spatial mode) lazily loads `web/src/views/SpatialCockpitDemo.tsx` showcasing the collapsed rail (`Inbox / Agents / Fleet / Approvals`), single bottom pill ornament, companion Agent subwindow, multi-window `initScene` triggers, and 1-tap approval chips with zero hub setup.
- **Multi-window launch**: `web/src/lib/spatial.ts` exposes `openSpatialScene()`, `openAgentSpatialWindow(machineId, sessionId)` (wired in `web/src/views/chat/ChatView.tsx` and `web/src/views/AgentMenus.tsx` for Agent sessions only), and `openRemoteScreenSpatialWindow(machineId)` (wired in `web/src/views/machines/MachineDetail.tsx`).

## Localization (`en`, `zh-Hans`, `ja`)

All user-facing copy ships simultaneously in English, Simplified Chinese, and Japanese (`docs/protocol/i18n.md`):

- Native Android (`:spacepro`): `android/spacepro/src/main/res/values/strings.xml`, `android/spacepro/src/main/res/values-zh/strings.xml`, `android/spacepro/src/main/res/values-ja/strings.xml`, checked by `scripts/app/android_i18n_check.py`.
- WebSpatial (`web/`): `web/src/i18n/locales/en/agentmenus.json`, `web/src/i18n/locales/zh-Hans/agentmenus.json`, `web/src/i18n/locales/ja/agentmenus.json`, `machines-machinedetail.json`, and `spatial.json` in all three locales, checked by `web/src/i18n/catalog.test.ts`.

## Environment setup and local build

### Prerequisites

- **JDK 21** (required by Gradle 9.8.2 and `android/build-logic` `jvmToolchain(21)`).
- **Android SDK** with `platforms;android-35`, `build-tools;35.0.0`, `platform-tools`, and `platforms;android-37.0` (needed when configuring the sibling `:app` module in the same Gradle build):

```bash
brew install --cask android-commandlinetools
export ANDROID_HOME="$HOME/Library/Android/sdk"
export ANDROID_SDK_ROOT="$ANDROID_HOME"
mkdir -p "$ANDROID_HOME/cmdline-tools"
ln -sfn /opt/homebrew/share/android-commandlinetools/cmdline-tools/latest "$ANDROID_HOME/cmdline-tools/latest"
yes | sdkmanager --sdk_root="$ANDROID_HOME" --licenses
sdkmanager --sdk_root="$ANDROID_HOME" \
  "platform-tools" \
  "platforms;android-35" \
  "build-tools;35.0.0" \
  "platforms;android-37.0" \
  "build-tools;37.0.0"
```

- **PICO CLI** (optional): install it with `npm install -g @picoxr/pico-cli` and check the environment with `pico-cli doctor --format json` ([installation guide](https://developer.picoxr.com/document/pico-cli-installation-guide.md)). Those are the only PICO CLI commands this guide relies on; for anything else (device, app or project commands) use `pico-cli --help` and the [official PICO CLI documentation](https://developer.picoxr.com/document/pico-cli/), since command names change between CLI releases.

### Building and testing the native APK

```bash
export JAVA_HOME="$(/usr/libexec/java_home -v 21)"
export ANDROID_HOME="$HOME/Library/Android/sdk"
export ANDROID_SDK_ROOT="$ANDROID_HOME"

cd android
./gradlew :spacepro:testDebugUnitTest :spacepro:lintDebug :spacepro:assembleDebug :spacepro:assembleRelease
```

Optional overrides for personal/store package IDs and version numbers:

```bash
./gradlew :spacepro:assembleRelease \
  -PpersonaSpaceProApplicationId=com.example.yourorg.persona.spacepro \
  -PpersonaSpaceProVersionCode=1 \
  -PpersonaSpaceProVersionName=V1.0.0
```

Generated APKs:
- Debug APK (signed with Android debug key, ready for sideloading): `android/spacepro/build/outputs/apk/debug/spacepro-debug.apk`
- Release APK (R8 shrunk, unsigned until signed with your release keystore): `android/spacepro/build/outputs/apk/release/spacepro-release-unsigned.apk`

### Verifying 16 KB alignment (`0x4000`) and APK metadata

```bash
APK=android/spacepro/build/outputs/apk/debug/spacepro-debug.apk
"$ANDROID_HOME/build-tools/35.0.0/zipalign" -c -P 16 4 "$APK"
"$ANDROID_HOME/build-tools/35.0.0/aapt2" dump badging "$APK" | grep -E "package:|targetSdkVersion:|native-code:|launchable-activity:"
apkanalyzer apk summary "$APK"
```

Verify every packaged `.so` has uncompressed storage (`compress_type == 0`), a 16 KB ZIP offset, and `PT_LOAD p_align >= 0x4000`.

### Building and testing WebSpatial (`web/`)

```bash
cd web
npm run check:deps
npm run lint
npm run typecheck
npx vitest run src/lib/spatial.test.ts src/i18n/catalog.test.ts src/lib/manifest.test.ts
npm run build
npm run build:core-only
```

## Phase 1 hardening (#21529)

- **Detached Agent windows stay bound**: `android/spacepro/src/main/kotlin/persona/spacepro/state/DetachedWindowBinding.kt` resolves a pop-out window's Agent from its own bundle once. A window restored without one adopts the pop-out that existed when it first appeared and never follows later pop-outs, the selected Agent or the first session; with nothing to adopt it asks to be opened again.
- **Remote Screen survives cold starts and reconnects**: `android/spacepro/src/main/kotlin/persona/spacepro/state/RemoteScreenTargets.kt` derives a window's target from the machine list and the connection recorded when the workspace connects. A `persona.spacepro.ACTION_OPEN_REMOTE_SCREEN` deep link for a machine the hub has not listed yet opens its window, which shows "waiting for this computer" until the machine appears; it never switches to another machine. Once the hub has listed its computers and the requested one is not among them, the window says so. A hydrated window uses the hub address the client was paired with; one opened from the computer list uses the route the connection is currently on.
- **Terminal fits its window and takes a keyboard**: `android/spacepro/src/main/kotlin/persona/spacepro/state/TerminalGeometry.kt` fits columns and rows to the measured panel (replacing the fixed 88 × 26) and reports them to the hub as `terminal_input` `control`; `android/spacepro/src/main/kotlin/persona/spacepro/state/TerminalKeyMapper.kt` turns hardware keyboard keys into the key names `POST …/keys` takes (`enter`, `ctrl+c`, `shift+tab`, `f5`), the same names as the phone app and the web, queued so they reach the hub in the order typed. Tap the terminal output to type into it; Ctrl+Shift+letter (the usual copy / paste chord) is left to the system rather than sent as Ctrl+letter. Resizes are debounced while a window is dragged, and a reconnect resubscribes at the fitted size. When a session shows in both the inspector and its pop-out window, only the pop-out sets the size (`android/spacepro/src/main/kotlin/persona/spacepro/state/TerminalViewportArbiter.kt`) and the inspector follows; closing the pop-out hands the size back. In Demo Mode, typed text stays on the current `$ ` prompt line until Enter.
- **Voice orb records**: `android/spacepro/src/main/kotlin/persona/spacepro/voice/VoiceOrb.kt` is the orb's state machine; `Listen` starts the headset's speech recognizer (asking for the microphone once), shows partial results and sends the final transcript to the Assistant. A quick prompt or closing the orb stops listening, so nothing heard afterwards is sent. A headset without a speech service (or a model for the language), a refused microphone, no hub connection or a recognizer error each shows its own message.
- **Deferred to a later phase**: Android App Functions registration (needs `compileSdk 36`), a native RFB client in place of the hub `/screen` page, a 3D orb, photo attachments from the headset camera, CameraX scanning and a new-conversation button. The unused `com.pico.spatial.sense` and `com.pico.spatial.tracking` dependencies were removed; add them back with the feature that uses them.

## Installing and launching on PICO Space Pro

### Option A: Native APK via ADB

Enable Developer Mode and USB Debugging on the headset, verify `adb devices`, then install:

```bash
# Direct ADB install (debug APK)
adb install -r android/spacepro/build/outputs/apk/debug/spacepro-debug.apk

# Launch the main cockpit
adb shell am start -n com.example.persona.spacepro/persona.spacepro.platform.LaunchActivity

# Optional: trigger PICO OS 6 hook intents directly
adb shell am start -a persona.spacepro.ACTION_ENTER_DEMO -n com.example.persona.spacepro/persona.spacepro.platform.LaunchActivity
adb shell am start -a persona.spacepro.ACTION_START_QR_PAIRING -n com.example.persona.spacepro/persona.spacepro.platform.LaunchActivity
```

On first launch without a hub, tap **No hub? Try the demo** to explore Assistant, Agents, the companion Subwindow, the Needs You floating toolbar, detached Agent windows, Remote Screen, and the volumetric Voice Orb immediately.

### Option B: WebSpatial instant launch (no APK install)

Serve the built Persona hub UI over HTTPS (`https://<hub address>`), then open `https://<hub address>/?spatial=1` in the headset's browser. To start it from a computer instead, use the URL-launch command your PICO CLI version lists in `pico-cli --help`.

You can also preview spatial CSS and multi-window affordances in a desktop browser by appending `?spatial=1` to any Persona web URL.

## Packaging and publishing to PICO Vibe Lab and PICO Store

### 1. Regenerate layered 3D launcher icons (`PXRC-Package-R1001`)

When updating the 1024 × 1024 background and foreground icon layers, regenerate the layer PNGs, their SDF maps and the `icon_3d_list` / `icon_sdf_list` arrays with PICO's official spatial icon tooling (see the PICO developer documentation for the current tool and its options), and replace the files under `android/spacepro/src/main/res/` in place.

Confirm `array/icon_3d_list`, `array/icon_sdf_list`, `icon_3d_layer_{0,1}.png`, `icon_3d_sdf_{0,1}.png`, and `mipmap-xxxhdpi/ic_spatial_launcher.png` are present in the release APK via `aapt2 dump resources`.

### 2. Sign the release APK

Never commit keystores or signing passwords to git. Sign `android/spacepro/build/outputs/apk/release/spacepro-release-unsigned.apk` locally after aligning to 16 KB boundaries:

```bash
"$ANDROID_HOME/build-tools/35.0.0/zipalign" -f -P 16 4 \
  android/spacepro/build/outputs/apk/release/spacepro-release-unsigned.apk \
  spacepro-release-aligned.apk

"$ANDROID_HOME/build-tools/35.0.0/apksigner" sign \
  --ks /path/to/your-release.keystore \
  --ks-key-alias <key-alias> \
  --out spacepro-release-signed.apk \
  spacepro-release-aligned.apk

"$ANDROID_HOME/build-tools/35.0.0/apksigner" verify --verbose spacepro-release-signed.apk
```

### 3. Publish via PICO Vibe Lab

`android/spacepro/vibelab.yaml` follows the PICO Vibe Lab publishing schema (`category: application`, `tech_stack: android_spatial`, `version.name: V1.0.0`). Store-review captures belong in a local `assets/` directory inside `android/spacepro` (ignored by `android/spacepro/.gitignore`):

- `assets/icon-1024.jpg` (1024 × 1024 JPEG review icon)
- `assets/landscape-2560x1440.png` (2560 × 1440 hero screenshot from headset)
- `assets/detail-1-cockpit.png` through `assets/detail-4-remote-screen.png` (2560 × 1440 runtime screenshots)

Then publish from `android/spacepro/` with the Vibe Lab release client for your region. It is published on npm with a region suffix (`@picoxr/pico-release-cli-us` or `@picoxr/pico-release-cli-row`); its sign-in, upload and status commands are listed by its own help, so check them before scripting anything:

```bash
cd android/spacepro
npx @picoxr/pico-release-cli-<us|row> --help
```

### 4. PICO Store submission checklist

- Unique production `applicationId` passed via `-PpersonaSpaceProApplicationId` (replace `com.example.persona.spacepro`).
- Release APK signed with a release keystore (`v2`/`v3` scheme) and verified with `zipalign -c -P 16 4` and 16 KB ELF `p_align == 0x4000`.
- `PXRC-Package-R1001` 2–3 layer 1024 × 1024 spatial icon + SDF maps verified inside the signed release APK.
- Camera (`CAMERA`) and microphone (`RECORD_AUDIO`) permission rationales declared in the store privacy listing (used solely for hub QR pairing and voice prompts; both are optional when using manual pairing or Demo Mode).
- Runtime captures verified on physical PICO Space Pro hardware in both light/dark environments and passthrough mixed reality.
