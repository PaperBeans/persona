package persona.platform.phonetools.control

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.add
import kotlinx.serialization.json.addJsonObject
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
import java.util.concurrent.atomic.AtomicReference

/**
 * Runs the five `phone_control` operations on the phone's default display:
 *
 * - `device_state`: the switch, permissions, lock state and active task.
 * - `observe`: the element table, prompt summary, optional screenshot, the passive safety verdict and verification-code
 *   metadata (never the code).
 * - `action`: one UI action, after the [SafetyGatePolicy] (a `tap_xy` is checked against the element under the point).
 *   A gated action does nothing and answers `gated: true` with `waiting_for`; `launch_app` never accepts `://`.
 * - `session`: task id, step and status; `done` / `failed` / `cancelled` end the task.
 * - `otp_consume`: hands one verification code to the caller, once, while OTP auto-login is allowed.
 *
 * Every call is refused with `control_disabled` while the switch is off. `observe` and `action` run one at a time;
 * `action` and `otp_consume` are idempotent per `idempotency_key` (or call id) through [PhoneControlCallGate].
 */
class PhoneControlExecutor(
    private val screenFactory: () -> ScreenPort,
    private val masterEnabledProvider: () -> Boolean,
    private val safetyPolicyProvider: () -> SafetyGateConfig,
    private val deviceStateProvider: DeviceControlStateProvider,
    private val onSessionLifecycle: (active: Boolean, terminal: Boolean) -> Unit = { _, _ -> },
    private val callGate: PhoneControlCallGate = PhoneControlCallGate(),
    private val handedOutCodes: () -> Set<String> = { emptySet() },
) {
    private val gate = SafetyGatePolicy(safetyPolicyProvider)
    private val screenRef = AtomicReference<ScreenPort?>(null)
    private val executionMutex = Mutex()

    @Volatile
    private var lastSnapshot: ScreenSnapshot? = null

    @Volatile
    private var lastKnownStep: Int = 0

    private val _controlState = MutableStateFlow(OverlayControlState())
    val controlState: StateFlow<OverlayControlState> = _controlState.asStateFlow()

    val activeTaskId: String
        get() = _controlState.value.taskId.orEmpty()

    val hasActiveSession: Boolean
        get() = _controlState.value.taskId != null

    private fun screen(): ScreenPort {
        screenRef.get()?.let { return it }
        val created = screenFactory()
        return if (screenRef.compareAndSet(null, created)) created else screenRef.get()!!
    }

    suspend fun execute(call: PhoneControlCall): PhoneControlResult {
        if (!masterEnabledProvider()) {
            return PhoneControlResult.error("control_disabled", "Remote phone control is turned off on phone")
        }
        return try {
            val payload = when (call.op) {
                "device_state" -> deviceState()
                "observe" -> executionMutex.withLock { observe(call.args) }
                "action" -> executeIdempotent(call) { executionMutex.withLock { executeAction(call.args) } }
                "session" -> syncSession(call.args)
                "otp_consume" -> executeIdempotent(call) { consumeOtp(call.args) }
                else -> throw PhoneControlException("invalid_params", "Unsupported op: ${call.op}")
            }
            PhoneControlResult.ok(payload)
        } catch (err: PhoneControlException) {
            PhoneControlResult.error(err.code, err.message)
        }
    }

    private suspend fun executeIdempotent(call: PhoneControlCall, block: suspend () -> JsonObject): JsonObject {
        val key = call.idempotencyKey.ifBlank { call.callId }
        return when (val begin = callGate.begin(key)) {
            is PhoneControlCallGate.Begin.Cached -> begin.value
            is PhoneControlCallGate.Begin.Follower -> begin.deferred.await()
            PhoneControlCallGate.Begin.Leader -> {
                try {
                    val result = block()
                    callGate.complete(key, result)
                    result
                } catch (t: Throwable) {
                    callGate.fail(key, t)
                    throw t
                }
            }
        }
    }

    private fun ensureAccessibilityReady() {
        val snap = deviceStateProvider.snapshot()
        if (!snap.masterEnabled) {
            throw PhoneControlException("control_disabled", "Remote phone control is turned off on phone")
        }
        if (!snap.permissions.accessibility || !snap.helperAvailable) {
            throw PhoneControlException("accessibility_offline", "Accessibility service is not enabled on phone")
        }
    }

    fun deviceState(): JsonObject =
        deviceStateProvider.snapshot().toResultJson(activeTaskId, _controlState.value)

    private suspend fun observe(body: JsonObject): JsonObject {
        ensureAccessibilityReady()
        val taskId = body.string("task_id")
        val includeScreenshot = body["include_screenshot"]?.jsonPrimitive?.booleanOrNull ?: false
        val maxEdge = (body["screenshot_max_edge"]?.jsonPrimitive?.intOrNull ?: ScreenshotEncoder.DEFAULT_MAX_EDGE)
            .coerceIn(ScreenshotEncoder.MIN_MAX_EDGE, ScreenshotEncoder.MAX_MAX_EDGE)
        val quality = (body["screenshot_quality"]?.jsonPrimitive?.intOrNull ?: ScreenshotEncoder.DEFAULT_QUALITY)
            .coerceIn(ScreenshotEncoder.MIN_QUALITY, ScreenshotEncoder.MAX_QUALITY)
        val includeOtpMeta = body["include_otp_meta"]?.jsonPrimitive?.booleanOrNull
            ?: body["include_notifications"]?.jsonPrimitive?.booleanOrNull
            ?: true
        val appHint = body.string("app_hint")
        val sinceMs = body["since_ms"]?.jsonPrimitive?.longOrNull ?: 0L

        if (taskId != null) {
            ensureSessionTaskId(taskId)
            rememberStep(body["step"]?.jsonPrimitive?.intOrNull ?: lastKnownStep)
            onSessionLifecycle(true, false)
        }

        val captured = screen().captureSnapshot(
            includeScreenshot = includeScreenshot,
            screenshotMaxEdge = maxEdge,
            screenshotQuality = quality,
        )
        lastSnapshot = captured
        // A code already read or filled stays on screen (in the field it was typed into); it is not sent again.
        val snap = captured.maskingCodes(handedOutCodes())

        val policy = safetyPolicyProvider()
        val otpMeta = if (includeOtpMeta && policy.allowNotificationOtpAutoLogin) {
            screen().findLatestOtp(sinceMs = sinceMs, appHint = appHint)?.toMeta() ?: OtpMeta(available = false)
        } else {
            OtpMeta(available = false)
        }
        val passiveVerdict = gate.evaluate(
            ActionRiskContext(
                actionName = "observe",
                currentPackage = snap.topPackage.orEmpty(),
                visibleTexts = snap.visibleTexts,
                hasPasswordField = snap.hasPasswordField,
            ),
        )

        return buildJsonObject {
            put("snapshot_id", snap.snapshotId)
            put("display_id", snap.displayId)
            put("width", snap.width)
            put("height", snap.height)
            snap.topPackage?.let { put("top_package", it) }
            put("using_virtual_display", false)
            put("has_password_field", snap.hasPasswordField)
            put("ime_visible", snap.imeVisible)
            snap.windowDiagnostics?.let { put("window_diagnostics", it) }
            put("ui_hash", snap.uiHash)
            put("prompt_summary", snap.toPromptSummary())
            putJsonArray("elements") {
                snap.elements.take(MAX_ELEMENTS).forEach { e ->
                    addJsonObject {
                        put("ref", e.ref)
                        put("role", e.role)
                        put("name", if (e.secret) "[secret]" else e.name)
                        put("center_x", e.centerX)
                        put("center_y", e.centerY)
                        putJsonArray("bounds") { e.bounds.forEach { add(it) } }
                        e.resourceId?.let { put("resource_id", it) }
                        put("clickable", e.clickable)
                        put("editable", e.editable)
                        put("scrollable", e.scrollable)
                        put("focused", e.focused)
                        put("secret", e.secret)
                        put("placeholder", e.placeholder)
                        putJsonArray("states") { e.states.forEach { add(it) } }
                    }
                }
            }
            putJsonArray("visible_texts") { snap.visibleTexts.take(MAX_ELEMENTS).forEach { add(it) } }
            put("safety_policy", policy.toJson())
            put("otp_allowed", policy.allowNotificationOtpAutoLogin)
            put("otp_meta", otpMeta.toJson())
            put("screenshot", snap.screenshot?.toJson() ?: JsonNull)
            put("screenshot_omitted_reason", snap.screenshotOmittedReason)
            if (passiveVerdict is GateDecision.RequirePhone) {
                putJsonObject("screen_gate") {
                    put("gated", true)
                    put("waiting_for", passiveVerdict.waitingFor)
                    put("reason", passiveVerdict.reason)
                    passiveVerdict.app?.let { put("app", it) }
                }
            } else {
                put("screen_gate", JsonNull)
            }
            put("overlay_control", _controlState.value.toJson())
        }
    }

    private suspend fun executeAction(body: JsonObject): JsonObject {
        ensureAccessibilityReady()
        val taskId = body.string("task_id")
        val snapshotId = body.string("snapshot_id").orEmpty()
        val action = body.string("action")?.lowercase().orEmpty()
        val params = (body["params"] as? JsonObject) ?: (body["args"] as? JsonObject) ?: JsonObject(emptyMap())
        if (action.isEmpty()) {
            throw PhoneControlException("invalid_params", "action is required")
        }
        if (taskId != null) {
            ensureSessionTaskId(taskId)
            rememberStep(body["step"]?.jsonPrimitive?.intOrNull ?: lastKnownStep)
            onSessionLifecycle(true, false)
        }

        val snap = lastSnapshot
        val app = snap?.topPackage
        val ref = params.string("ref")
        val tapX = params["x"]?.jsonPrimitive?.intOrNull
        val tapY = params["y"]?.jsonPrimitive?.intOrNull
        val targetEl = when {
            ref != null -> snap?.findRef(ref)
            action == "tap_xy" && tapX != null && tapY != null -> snap?.findElementAt(tapX, tapY)
            else -> null
        }
        val explicitReason = params.string("reason") ?: params.string("message")
        val targetLabel = listOfNotNull(
            targetEl?.name?.takeIf { it.isNotBlank() },
            // The text typed into a field is not a target label: a search for "pay now" must not trip the payment gate.
            params.string("text")?.takeIf { action != "input_text" },
            explicitReason,
        ).joinToString(" ")

        val verdict = gate.evaluate(
            ActionRiskContext(
                actionName = action,
                targetLabel = targetLabel,
                targetResourceId = targetEl?.resourceId.orEmpty(),
                currentPackage = app.orEmpty(),
                visibleTexts = snap?.visibleTexts.orEmpty(),
                hasPasswordField = snap?.hasPasswordField ?: false,
            ),
        )
        if (verdict is GateDecision.RequirePhone) {
            return actionResult(
                ok = false,
                gated = true,
                waitingFor = verdict.waitingFor,
                reason = verdict.reason,
                app = verdict.app ?: app,
            )
        }

        val port = screen()
        val sid = snapshotId.ifBlank { snap?.snapshotId.orEmpty() }
        var apps: JsonArray? = null
        var otp: ExtractedOtp? = null
        val outcome: ActionOutcome = when (action) {
            "tap" -> port.tapRef(ref ?: return actionFailed("tap requires params.ref", app), sid)
            "tap_xy" -> port.tapXY(
                tapX ?: return actionFailed("tap_xy requires params.x", app),
                tapY ?: return actionFailed("tap_xy requires params.y", app),
            )
            "double_tap" -> port.doubleTapRef(ref ?: return actionFailed("double_tap requires params.ref", app), sid)
            "long_press" -> port.longPressRef(ref ?: return actionFailed("long_press requires params.ref", app), sid)
            "swipe" -> {
                fun coord(name: String) = params[name]?.jsonPrimitive?.intOrNull
                port.swipe(
                    coord("x1") ?: return actionFailed("swipe requires params.x1", app),
                    coord("y1") ?: return actionFailed("swipe requires params.y1", app),
                    coord("x2") ?: return actionFailed("swipe requires params.x2", app),
                    coord("y2") ?: return actionFailed("swipe requires params.y2", app),
                    (params["duration_ms"]?.jsonPrimitive?.intOrNull ?: 320).coerceIn(50, 2000).toLong(),
                )
            }
            "scroll" -> port.scroll(ref, sid.ifBlank { null }, down = !params.string("direction").equals("up", ignoreCase = true))
            "input_text" -> port.inputText(
                ref,
                sid.ifBlank { null },
                params["text"]?.jsonPrimitive?.contentOrNull ?: return actionFailed("input_text requires params.text", app),
                params["clear_first"]?.jsonPrimitive?.booleanOrNull ?: true,
            )
            "press_back" -> port.pressBack()
            "press_home" -> port.pressHome()
            "press_recents" -> port.pressRecents()
            "launch_app" -> {
                val target = params.string("app") ?: return actionFailed("launch_app requires params.app", app)
                if (target.contains("://")) {
                    return actionFailed("URI scheme deep links are forbidden; launch apps by package or app name only", app)
                }
                port.launchApp(target)
            }
            "list_apps" -> {
                val listed = port.listLaunchableApps().take(MAX_LISTED_APPS)
                apps = buildJsonArray {
                    listed.forEach { a ->
                        addJsonObject {
                            put("package_name", a.packageName)
                            put("label", a.label)
                        }
                    }
                }
                ActionOutcome.Ok("Listed ${listed.size} launchable apps", uiChanged = false)
            }
            "wait" -> {
                val ms = (params["ms"]?.jsonPrimitive?.intOrNull ?: 1500).coerceIn(200, 10_000).toLong()
                port.waitMs(ms)
                ActionOutcome.Ok("Waited ${ms}ms", uiChanged = false)
            }
            "fill_verification_code" -> port.fillVerificationCode(
                ref = ref,
                snapshotId = sid.ifBlank { null },
                otpId = params.string("otp_id"),
                appHint = params.string("app_hint"),
                sinceMs = params["since_ms"]?.jsonPrimitive?.longOrNull ?: 0L,
                clearFirst = params["clear_first"]?.jsonPrimitive?.booleanOrNull ?: true,
            )
            "read_verification_code" -> {
                val found = port.consumeOtp(
                    sinceMs = params["since_ms"]?.jsonPrimitive?.longOrNull ?: 0L,
                    appHint = params.string("app_hint"),
                    otpId = params.string("otp_id"),
                    consume = true,
                )
                if (found == null) {
                    ActionOutcome.Failed("No recent unconsumed verification code found in notifications")
                } else {
                    otp = found
                    ActionOutcome.Ok("Read verification code from ${found.senderOrTitle} (${found.packageName})", uiChanged = false)
                }
            }
            else -> return actionFailed("Unsupported action: $action", app)
        }

        return when (outcome) {
            is ActionOutcome.Ok -> actionResult(ok = true, app = app, detail = outcome.detail, uiChanged = outcome.uiChanged, apps = apps, otp = otp)
            is ActionOutcome.Failed -> actionResult(ok = false, app = app, detail = outcome.error, error = outcome.error, apps = apps)
        }
    }

    private suspend fun consumeOtp(body: JsonObject): JsonObject {
        if (!safetyPolicyProvider().allowNotificationOtpAutoLogin) {
            return buildJsonObject {
                put("ok", false)
                put("gated", true)
                put("waiting_for", "login_verification")
                put("reason", "Notification OTP auto-login is disabled on phone")
            }
        }
        val consume = body["consume"]?.jsonPrimitive?.booleanOrNull ?: true
        val found = screen().consumeOtp(
            windowMs = (body["window_ms"]?.jsonPrimitive?.longOrNull ?: 180_000L).coerceIn(1_000L, 600_000L),
            sinceMs = body["since_ms"]?.jsonPrimitive?.longOrNull ?: 0L,
            appHint = body.string("app_hint"),
            otpId = body.string("otp_id"),
            consume = consume,
        ) ?: return buildJsonObject {
            put("ok", false)
            put("available", false)
            put("gated", false)
            put("reason", "No matching unconsumed OTP found")
        }
        return buildJsonObject {
            put("ok", true)
            put("available", true)
            put("gated", false)
            put("otp_id", found.otpId)
            put("code", found.code)
            put("package_name", found.packageName)
            put("sender", found.senderOrTitle)
            put("posted_at_ms", found.postedAtMs)
            put("redacted_preview", found.redactedPreview)
            put("consumed", consume)
        }
    }

    private fun syncSession(body: JsonObject): JsonObject {
        val taskId = body.string("task_id") ?: throw PhoneControlException("invalid_params", "task_id is required")
        val status = body.string("status")?.lowercase().orEmpty()
        ensureSessionTaskId(taskId)
        rememberStep(body["step"]?.jsonPrimitive?.intOrNull ?: lastKnownStep)
        if (body["clear_flags"]?.jsonPrimitive?.booleanOrNull == true) {
            _controlState.value = OverlayControlState(taskId = taskId)
        }
        val control = _controlState.value
        if (status in TERMINAL_STATUSES) {
            endSession()
            onSessionLifecycle(false, true)
        } else {
            onSessionLifecycle(true, false)
        }
        return buildJsonObject {
            put("task_id", taskId)
            put("overlay_control", control.toJson())
        }
    }

    /** Forgets the current task and its cached screen, for example when the switch turns off or the hub stays away. */
    fun resetSession() {
        endSession()
    }

    private fun endSession() {
        _controlState.value = OverlayControlState()
        lastKnownStep = 0
        lastSnapshot = null
        screenRef.get()?.clearCaches()
    }

    private fun ensureSessionTaskId(taskId: String) {
        if (_controlState.value.taskId != taskId) {
            _controlState.value = OverlayControlState(taskId = taskId)
            lastKnownStep = 0
        }
    }

    private fun rememberStep(step: Int) {
        if (step > 0) {
            lastKnownStep = step
        }
    }

    private fun actionFailed(msg: String, app: String? = null): JsonObject =
        actionResult(ok = false, app = app, detail = msg, error = msg)

    private fun actionResult(
        ok: Boolean,
        gated: Boolean = false,
        waitingFor: String? = null,
        reason: String? = null,
        app: String? = null,
        detail: String? = null,
        uiChanged: Boolean = false,
        apps: JsonArray? = null,
        otp: ExtractedOtp? = null,
        error: String? = null,
    ): JsonObject = buildJsonObject {
        put("ok", ok)
        put("gated", gated)
        put("waiting_for", waitingFor)
        put("reason", reason)
        put("app", app)
        put("detail", detail)
        put("ui_changed", uiChanged)
        put("paused_on_phone", false)
        put("cancelled_on_phone", false)
        put("apps", apps ?: JsonArray(emptyList()))
        if (otp != null) {
            putJsonObject("otp") {
                put("available", true)
                put("otp_id", otp.otpId)
                put("code", otp.code)
                put("sender", otp.senderOrTitle)
                put("package_name", otp.packageName)
                put("posted_at_ms", otp.postedAtMs)
                put("redacted_preview", otp.redactedPreview)
            }
        } else {
            put("otp", JsonNull)
        }
        error?.let { put("error", it) }
        put("overlay_control", _controlState.value.toJson())
    }

    private fun ScreenSnapshot.maskingCodes(codes: Set<String>): ScreenSnapshot {
        if (codes.isEmpty()) return this
        fun mask(text: String): String = codes.fold(text) { acc, code -> OtpExtractor.redactCode(acc, code) }
        return copy(
            elements = elements.map { e ->
                val name = mask(e.name)
                val placeholder = e.placeholder?.let(::mask)
                if (name == e.name && placeholder == e.placeholder) e else e.copy(name = name, placeholder = placeholder)
            },
            visibleTexts = visibleTexts.map(::mask),
        )
    }

    private fun JsonObject.string(key: String): String? =
        this[key]?.jsonPrimitive?.contentOrNull?.trim()?.takeIf { it.isNotEmpty() }

    internal companion object {
        const val MAX_ELEMENTS = 100
        const val MAX_LISTED_APPS = 80
        val TERMINAL_STATUSES = setOf("done", "failed", "cancelled")
    }
}
