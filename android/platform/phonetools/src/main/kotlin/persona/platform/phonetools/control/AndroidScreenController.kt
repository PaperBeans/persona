package persona.platform.phonetools.control

import android.accessibilityservice.AccessibilityService
import android.content.Context
import android.content.Intent
import android.graphics.Rect
import android.view.Display
import android.view.accessibility.AccessibilityNodeInfo
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import kotlin.math.roundToInt

/**
 * [ScreenPort] on the phone's default display, driven through [PhoneControlAccessibilityService]: it reads the
 * windows the person sees and acts on them in the foreground. Verification codes come from the in-memory
 * [NotificationBuffer]. A call while the service is not connected fails with `accessibility_offline`.
 */
internal class AndroidScreenController(
    private val context: Context,
    private val notifications: NotificationBuffer,
    private val serviceProvider: () -> PhoneControlAccessibilityService? = { PhoneControlAccessibilityService.instance.value },
) : ScreenPort {

    private val nodeCache = ConcurrentHashMap<String, List<CollectedNode>>()

    private fun requireA11y(): PhoneControlAccessibilityService =
        serviceProvider() ?: throw PhoneControlException("accessibility_offline", "Accessibility service is not connected")

    override suspend fun captureSnapshot(
        includeScreenshot: Boolean,
        screenshotMaxEdge: Int,
        screenshotQuality: Int,
    ): ScreenSnapshot = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val width = context.resources.displayMetrics.widthPixels
        val height = context.resources.displayMetrics.heightPixels
        var collected: CollectedScreen
        var topPkg: String?
        var attempt = 0
        while (true) {
            collected = ScreenTreeCollector.collect(
                windows = a11y.windowsOnDisplay(Display.DEFAULT_DISPLAY),
                width = width,
                height = height,
                ownPackage = context.packageName,
            )
            // Some launchers and system screens expose no interactive window list; fall back to the active root.
            if (collected.nodes.isEmpty()) {
                val activeRoot = runCatching { a11y.rootInActiveWindow }.getOrNull()
                if (activeRoot != null) {
                    val fromRoot = ScreenTreeCollector.collectFromRootNode(activeRoot, width, height, collected.imeVisible)
                    if (fromRoot.nodes.isNotEmpty() || fromRoot.topPackage != null) {
                        collected = fromRoot
                    }
                }
            }
            topPkg = collected.topPackage
                ?: runCatching { a11y.rootInActiveWindow?.packageName?.toString() }.getOrNull()
            // A screen in transition can briefly report nothing: retry a couple of times before answering empty.
            if (collected.nodes.isNotEmpty() || !topPkg.isNullOrBlank() || attempt >= EMPTY_TREE_RETRY_COUNT) break
            attempt++
            delay(EMPTY_TREE_RETRY_DELAY_MS)
        }

        val snapshotId = "snap_${UUID.randomUUID().toString().take(8)}"
        nodeCache.clear()
        val _ = nodeCache.put(snapshotId, collected.nodes)

        val capture = if (includeScreenshot) {
            a11y.captureScreenshotJpeg(Display.DEFAULT_DISPLAY, screenshotMaxEdge, screenshotQuality)
        } else {
            ScreenshotCaptureResult()
        }

        ScreenSnapshot(
            snapshotId = snapshotId,
            displayId = Display.DEFAULT_DISPLAY,
            width = width,
            height = height,
            topPackage = topPkg,
            elements = collected.nodes.map { it.element },
            visibleTexts = collected.visibleTexts,
            hasPasswordField = collected.hasPasswordField,
            uiHash = collected.uiHash,
            imeVisible = collected.imeVisible,
            windowDiagnostics = collected.diagnostics,
            screenshot = capture.payload,
            screenshotOmittedReason = capture.omittedReason,
        )
    }

    override suspend fun tapRef(ref: String, snapshotId: String): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val entry = resolveNode(ref, snapshotId) ?: return@withContext ActionOutcome.Failed("ref_expired:$ref")
        if (findClickableAncestor(entry.node)?.performAction(AccessibilityNodeInfo.ACTION_CLICK) == true) {
            delay(ACTION_SETTLE_MS)
            return@withContext ActionOutcome.Ok("Clicked $ref (${entry.element.name.take(24)})")
        }
        val rect = Rect().also { entry.node.getBoundsInScreen(it) }
        val ok = a11y.tap(Display.DEFAULT_DISPLAY, rect.centerX().toFloat(), rect.centerY().toFloat())
        delay(ACTION_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Tapped $ref at (${rect.centerX()},${rect.centerY()})") else ActionOutcome.Failed("Failed to tap $ref")
    }

    override suspend fun tapXY(x: Int, y: Int): ActionOutcome = withContext(Dispatchers.IO) {
        val ok = requireA11y().tap(Display.DEFAULT_DISPLAY, x.toFloat(), y.toFloat())
        delay(ACTION_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Tapped ($x,$y)") else ActionOutcome.Failed("Gesture cancelled")
    }

    override suspend fun doubleTapRef(ref: String, snapshotId: String): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val entry = resolveNode(ref, snapshotId) ?: return@withContext ActionOutcome.Failed("ref_expired:$ref")
        val ok = a11y.doubleTap(Display.DEFAULT_DISPLAY, entry.element.centerX.toFloat(), entry.element.centerY.toFloat())
        delay(ACTION_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Double tapped $ref") else ActionOutcome.Failed("Double tap cancelled")
    }

    override suspend fun longPressRef(ref: String, snapshotId: String): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val entry = resolveNode(ref, snapshotId) ?: return@withContext ActionOutcome.Failed("ref_expired:$ref")
        val ok = a11y.longPress(Display.DEFAULT_DISPLAY, entry.element.centerX.toFloat(), entry.element.centerY.toFloat())
        delay(LONG_PRESS_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Long pressed $ref") else ActionOutcome.Failed("Long press cancelled")
    }

    override suspend fun swipe(x1: Int, y1: Int, x2: Int, y2: Int, durationMs: Long): ActionOutcome = withContext(Dispatchers.IO) {
        val ok = requireA11y().swipe(Display.DEFAULT_DISPLAY, x1.toFloat(), y1.toFloat(), x2.toFloat(), y2.toFloat(), durationMs)
        delay(SCROLL_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Swiped ($x1,$y1)->($x2,$y2)") else ActionOutcome.Failed("Swipe cancelled")
    }

    override suspend fun scroll(ref: String?, snapshotId: String?, down: Boolean): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val entry = if (ref != null && snapshotId != null) resolveNode(ref, snapshotId) else null
        val scrollable = entry?.node?.let { findScrollableAncestor(it) }
        if (scrollable != null) {
            val action = if (down) AccessibilityNodeInfo.ACTION_SCROLL_FORWARD else AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD
            if (scrollable.performAction(action)) {
                delay(SCROLL_SETTLE_MS)
                return@withContext ActionOutcome.Ok("Scrolled ${if (down) "down" else "up"}")
            }
        }
        val w = context.resources.displayMetrics.widthPixels
        val h = context.resources.displayMetrics.heightPixels
        val upper = (h * 0.28f).roundToInt()
        val lower = (h * 0.72f).roundToInt()
        val (y1, y2) = if (down) lower to upper else upper to lower
        val ok = a11y.swipe(Display.DEFAULT_DISPLAY, w / 2f, y1.toFloat(), w / 2f, y2.toFloat(), 360L)
        delay(SCROLL_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Swiped to scroll ${if (down) "down" else "up"}") else ActionOutcome.Failed("Scroll failed")
    }

    override suspend fun inputText(
        ref: String?,
        snapshotId: String?,
        text: String,
        clearFirst: Boolean,
    ): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val node = resolveEditableNode(ref, snapshotId)
            ?: return@withContext ActionOutcome.Failed("No editable field found")
        val ok = a11y.setNodeText(node, text, clearFirst)
        delay(TEXT_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Entered text (${text.length} chars)") else ActionOutcome.Failed("Failed to set text on target field")
    }

    override suspend fun fillVerificationCode(
        ref: String?,
        snapshotId: String?,
        otpId: String?,
        appHint: String?,
        sinceMs: Long,
        clearFirst: Boolean,
    ): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val node = resolveEditableNode(ref, snapshotId)
            ?: return@withContext ActionOutcome.Failed("No editable field found for verification code")
        val otp = notifications.consumeOtp(sinceMs = sinceMs, appHint = appHint, otpId = otpId, consume = true)
            ?: return@withContext ActionOutcome.Failed("No unconsumed verification code found in notifications")
        val ok = a11y.setNodeText(node, otp.code, clearFirst)
        delay(TEXT_SETTLE_MS)
        if (ok) {
            ActionOutcome.Ok("Filled verification code from ${otp.senderOrTitle} (${otp.packageName})")
        } else {
            ActionOutcome.Failed("Failed to fill verification code into target field")
        }
    }

    override suspend fun pressBack(): ActionOutcome = globalAction(AccessibilityService.GLOBAL_ACTION_BACK, "Pressed Back", "Back action failed")

    override suspend fun pressHome(): ActionOutcome = globalAction(AccessibilityService.GLOBAL_ACTION_HOME, "Pressed Home", "Home action failed")

    override suspend fun pressRecents(): ActionOutcome =
        globalAction(AccessibilityService.GLOBAL_ACTION_RECENTS, "Opened Recents", "Recents action failed")

    private suspend fun globalAction(action: Int, done: String, failed: String): ActionOutcome = withContext(Dispatchers.IO) {
        val ok = requireA11y().performControlGlobalAction(action)
        delay(ACTION_SETTLE_MS)
        if (ok) ActionOutcome.Ok(done) else ActionOutcome.Failed(failed)
    }

    override suspend fun launchApp(packageOrName: String): ActionOutcome = withContext(Dispatchers.IO) {
        val query = packageOrName.trim()
        if (query.isEmpty()) {
            return@withContext ActionOutcome.Failed("launch_app requires params.app")
        }
        if (query.contains("://")) {
            return@withContext ActionOutcome.Failed("URI scheme deep links are forbidden; launch apps by package or app name only")
        }
        val pm = context.packageManager
        val resolvedPkg = if (pm.getLaunchIntentForPackage(query) != null) {
            query
        } else {
            listLaunchableApps().firstOrNull {
                it.label.equals(query, ignoreCase = true) ||
                    it.label.contains(query, ignoreCase = true) ||
                    it.packageName.equals(query, ignoreCase = true)
            }?.packageName
        } ?: return@withContext ActionOutcome.Failed("App not found: $query")
        val intent = pm.getLaunchIntentForPackage(resolvedPkg)
            ?: return@withContext ActionOutcome.Failed("App has no launcher activity: $resolvedPkg")
        val _ = intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        runCatching { context.startActivity(intent) }.exceptionOrNull()?.let {
            return@withContext ActionOutcome.Failed("Launch failed: ${it.message}")
        }
        delay(LAUNCH_SETTLE_MS)
        ActionOutcome.Ok("Launched $resolvedPkg")
    }

    override suspend fun listLaunchableApps(): List<LaunchableApp> = withContext(Dispatchers.IO) {
        val pm = context.packageManager
        val intent = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
        pm.queryIntentActivities(intent, 0)
            .map { info ->
                LaunchableApp(
                    packageName = info.activityInfo.packageName,
                    label = info.loadLabel(pm)?.toString()?.trim().orEmpty().ifBlank { info.activityInfo.packageName },
                )
            }
            .distinctBy { it.packageName }
            .sortedBy { it.label.lowercase() }
    }

    override suspend fun findLatestOtp(
        windowMs: Long,
        sinceMs: Long,
        appHint: String?,
        otpId: String?,
    ): ExtractedOtp? = notifications.findLatestOtp(windowMs = windowMs, sinceMs = sinceMs, appHint = appHint, otpId = otpId)

    override suspend fun consumeOtp(
        windowMs: Long,
        sinceMs: Long,
        appHint: String?,
        otpId: String?,
        consume: Boolean,
    ): ExtractedOtp? = notifications.consumeOtp(
        windowMs = windowMs,
        sinceMs = sinceMs,
        appHint = appHint,
        otpId = otpId,
        consume = consume,
    )

    override suspend fun waitMs(ms: Long) {
        delay(ms)
    }

    override fun clearCaches() {
        nodeCache.clear()
    }

    private fun resolveNode(ref: String, snapshotId: String): CollectedNode? {
        val trimmed = ref.trim()
        if (trimmed.isEmpty()) return null
        val bare = trimmed.removePrefix("@")
        val nodes = nodeCache[snapshotId] ?: nodeCache.values.firstOrNull() ?: return null
        return nodes.firstOrNull { it.element.ref == trimmed }
            ?: nodes.firstOrNull { it.element.ref.removePrefix("@").equals(bare, ignoreCase = true) }
    }

    private fun resolveEditableNode(ref: String?, snapshotId: String?): AccessibilityNodeInfo? {
        if (ref != null && snapshotId != null) {
            val matched = resolveNode(ref, snapshotId)?.node
            if (matched != null) {
                if (matched.isEditable) return matched
                findEditableDescendant(matched)?.let { return it }
            }
        }
        val nodes = snapshotId?.let { nodeCache[it] } ?: nodeCache.values.firstOrNull()
        return nodes?.firstOrNull { it.element.editable && it.element.focused }?.node
            ?: nodes?.firstOrNull { it.element.editable }?.node
    }

    private fun findEditableDescendant(root: AccessibilityNodeInfo): AccessibilityNodeInfo? {
        val queue = ArrayDeque<AccessibilityNodeInfo>()
        queue.add(root)
        var visited = 0
        while (queue.isNotEmpty() && visited++ < 32) {
            val cur = queue.removeFirst()
            if (cur.isEditable) return cur
            for (i in 0 until cur.childCount) {
                cur.getChild(i)?.let { queue.add(it) }
            }
        }
        return null
    }

    private fun findClickableAncestor(node: AccessibilityNodeInfo): AccessibilityNodeInfo? =
        findAncestor(node) { it.isClickable }

    private fun findScrollableAncestor(node: AccessibilityNodeInfo): AccessibilityNodeInfo? =
        findAncestor(node) { it.isScrollable }

    private inline fun findAncestor(node: AccessibilityNodeInfo, predicate: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
        var cur: AccessibilityNodeInfo? = node
        var depth = 0
        while (cur != null && depth++ < 8) {
            if (predicate(cur)) return cur
            cur = cur.parent
        }
        return null
    }

    private companion object {
        const val EMPTY_TREE_RETRY_COUNT = 2
        const val EMPTY_TREE_RETRY_DELAY_MS = 350L
        const val ACTION_SETTLE_MS = 220L
        const val LONG_PRESS_SETTLE_MS = 250L
        const val SCROLL_SETTLE_MS = 260L
        const val TEXT_SETTLE_MS = 180L
        const val LAUNCH_SETTLE_MS = 700L
    }
}
