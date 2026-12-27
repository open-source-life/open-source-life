package com.opensourcelife.mobile

import android.app.AppOpsManager
import android.app.usage.UsageEvents
import android.app.usage.UsageStatsManager
import android.content.Context
import android.os.Process
import java.time.LocalDate
import java.time.ZoneId

/** Union of resumed activities per package; clips sessions crossing local midnight. */
class UsageWindow(private val start: Long, private val end: Long) {
    private val active = mutableMapOf<String, MutableSet<String>>()
    private val since = mutableMapOf<String, Long>()
    private val totals = mutableMapOf<String, Long>()

    fun resume(pkg: String, activity: String, at: Long) {
        val activities = active.getOrPut(pkg) { mutableSetOf() }
        if (activities.isEmpty()) since[pkg] = at
        activities.add(activity)
    }

    fun pause(pkg: String, activity: String, at: Long) {
        val activities = active[pkg] ?: return
        activities.remove(activity)
        if (activities.isEmpty()) close(pkg, at)
    }

    private fun close(pkg: String, at: Long) {
        val from = since.remove(pkg) ?: return
        val duration = (minOf(at, end) - maxOf(from, start)).coerceAtLeast(0)
        totals[pkg] = (totals[pkg] ?: 0) + duration
        active.remove(pkg)
    }

    fun stop(at: Long) {
        active.keys.toList().forEach { close(it, at) }
    }

    fun result(): Map<String, Long> {
        stop(end)
        return totals.toMap()
    }
}

data class UsageSnapshot(
    val allowed: Boolean,
    val totalsByPackage: Map<String, Long>,
)

object UsageToday {
    @Suppress("DEPRECATION")
    fun hasAccess(context: Context): Boolean {
        val ops = context.getSystemService(AppOpsManager::class.java) ?: return false
        return ops.checkOpNoThrow(
            AppOpsManager.OPSTR_GET_USAGE_STATS,
            Process.myUid(),
            context.packageName,
        ) == AppOpsManager.MODE_ALLOWED
    }

    fun read(context: Context): UsageSnapshot {
        if (!hasAccess(context)) return UsageSnapshot(allowed = false, totalsByPackage = emptyMap())

        val zone = ZoneId.systemDefault()
        val date = LocalDate.now(zone)
        val start = date.atStartOfDay(zone).toInstant().toEpochMilli()
        val end = System.currentTimeMillis()
        // Yesterday seeds an activity that was already foreground at midnight.
        val usageStats = context.getSystemService(UsageStatsManager::class.java)
            ?: error("Android usage history is unavailable")
        val events = usageStats.queryEvents(
            date.minusDays(1).atStartOfDay(zone).toInstant().toEpochMilli(),
            end,
        ) ?: error("Android usage history is unavailable")

        val window = UsageWindow(start, end)
        val event = UsageEvents.Event()
        while (events.hasNextEvent()) {
            events.getNextEvent(event)
            val pkg = event.packageName ?: ""
            val activity = event.className ?: ""
            when (event.eventType) {
                UsageEvents.Event.ACTIVITY_RESUMED -> window.resume(pkg, activity, event.timeStamp)
                UsageEvents.Event.ACTIVITY_PAUSED -> window.pause(pkg, activity, event.timeStamp)
                UsageEvents.Event.SCREEN_NON_INTERACTIVE,
                UsageEvents.Event.DEVICE_SHUTDOWN,
                -> window.stop(event.timeStamp)
            }
        }
        return UsageSnapshot(allowed = true, totalsByPackage = window.result())
    }

    fun formatDuration(milliseconds: Long): String {
        if (milliseconds <= 0L) return "0m"
        val minutes = milliseconds / 60_000L
        if (minutes == 0L) return "<1m"
        if (minutes < 60L) return "${minutes}m"
        return "${minutes / 60L}h ${minutes % 60L}m"
    }
}
