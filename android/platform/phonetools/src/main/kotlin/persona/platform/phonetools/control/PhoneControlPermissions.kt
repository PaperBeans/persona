package persona.platform.phonetools.control

import android.app.Activity
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.os.PowerManager
import android.provider.Settings

/** Reads the system permissions remote screen control reports, and opens the settings screens that grant them. */
object PhoneControlPermissionsChecker {

    fun check(context: Context): PhoneControlPermissions = PhoneControlPermissions(
        accessibility = PhoneControlAccessibilityService.isEnabled(context),
        overlay = runCatching { Settings.canDrawOverlays(context) }.getOrDefault(false),
        batteryOptimizationIgnored = isIgnoringBatteryOptimizations(context),
        postNotifications = runCatching {
            context.getSystemService(NotificationManager::class.java)?.areNotificationsEnabled() ?: false
        }.getOrDefault(false),
    )

    fun isIgnoringBatteryOptimizations(context: Context): Boolean =
        context.getSystemService(PowerManager::class.java)?.isIgnoringBatteryOptimizations(context.packageName) ?: false

    fun openAccessibilitySettings(context: Context) {
        launch(context, Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS))
    }

    /** Android's battery optimization list, where the person can let Persona run unrestricted. */
    fun openBatteryOptimizationSettings(context: Context) {
        launch(context, Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
    }

    private fun launch(context: Context, intent: Intent) {
        if (context !is Activity) {
            val _ = intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        context.startActivity(intent)
    }
}
