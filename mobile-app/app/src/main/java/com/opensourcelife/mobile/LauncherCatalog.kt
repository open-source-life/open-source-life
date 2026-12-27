package com.opensourcelife.mobile

import android.app.role.RoleManager
import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.os.Build
import android.os.SystemClock
import android.provider.Settings
import org.json.JSONArray

data class LaunchableApp(
    val id: String,
    val name: String,
) {
    val packageName: String get() = id.substringBefore('/')
}

/** Intentional search: requires a non-blank query and matches app names case-insensitively. */
fun searchApps(apps: List<LaunchableApp>, query: String): List<LaunchableApp> {
    val text = query.trim().lowercase()
    if (text.isEmpty()) return emptyList()
    return apps.filter { it.name.lowercase().contains(text) }
}

/**
 * Manages installed launcher apps (background-safe with 5-minute TTL + package-change invalidation),
 * up to 5 ordered favorite home apps, default home role checks, and direct app launching.
 */
class LauncherRepository(context: Context) {
    private val appContext = context.applicationContext
    private val storage = appContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val lock = Any()

    @Volatile private var revision = 0L
    @Volatile private var cachedApps: List<LaunchableApp> = emptyList()
    private var cachedRevision = -1L
    private var cachedAt = 0L
    private var registered = false

    private val packageChangedReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            invalidateCache()
        }
    }

    fun registerPackageWatcher() {
        synchronized(lock) {
            if (registered) return
            val filter = IntentFilter().apply {
                addAction(Intent.ACTION_PACKAGE_ADDED)
                addAction(Intent.ACTION_PACKAGE_REMOVED)
                addAction(Intent.ACTION_PACKAGE_CHANGED)
                addAction(Intent.ACTION_PACKAGE_REPLACED)
                addDataScheme("package")
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                appContext.registerReceiver(packageChangedReceiver, filter, Context.RECEIVER_EXPORTED)
            } else {
                @Suppress("DEPRECATION")
                appContext.registerReceiver(packageChangedReceiver, filter)
            }
            registered = true
        }
    }

    fun unregisterPackageWatcher() {
        synchronized(lock) {
            if (!registered) return
            runCatching { appContext.unregisterReceiver(packageChangedReceiver) }
            registered = false
        }
    }

    fun invalidateCache() {
        revision++
    }

    /** Queries PackageManager; call off the UI thread. */
    fun loadApps(forceRefresh: Boolean = false): List<LaunchableApp> {
        val version = revision
        val now = SystemClock.elapsedRealtime()
        if (!forceRefresh && cachedRevision == version && cachedApps.isNotEmpty() && now - cachedAt < CACHE_TTL_MS) {
            return cachedApps
        }
        val pm = appContext.packageManager
        val intent = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
        val rows = pm.queryIntentActivities(intent, 0)
            .filter { it.activityInfo.packageName != appContext.packageName && it.activityInfo.exported }
            .map {
                LaunchableApp(
                    id = ComponentName(it.activityInfo.packageName, it.activityInfo.name).flattenToString(),
                    name = it.loadLabel(pm).toString(),
                )
            }
            .distinctBy { it.id }
            .sortedWith(compareBy({ it.name.lowercase() }, { it.id }))
        cachedApps = rows
        cachedRevision = version
        cachedAt = now
        return rows
    }

    fun loadFavorites(): List<String> {
        val raw = storage.getString(KEY_FAVORITES, "[]") ?: "[]"
        return runCatching {
            val array = JSONArray(raw)
            List(array.length()) { array.getString(it) }
        }.getOrDefault(emptyList())
    }

    fun loadAvailableFavorites(apps: List<LaunchableApp>): List<String> {
        val available = apps.mapTo(HashSet(apps.size)) { it.id }
        return loadFavorites().filter(available::contains)
    }

    fun saveFavorites(ids: List<String>, availableApps: List<LaunchableApp>? = null) {
        val distinct = ids.distinct()
        require(distinct.size <= MAX_FAVORITES) { "Choose up to five apps" }
        if (availableApps != null) {
            val available = availableApps.mapTo(HashSet(availableApps.size)) { it.id }
            require(distinct.all { it in available }) { "One of these apps is no longer available" }
        }
        check(storage.edit().putString(KEY_FAVORITES, JSONArray(distinct).toString()).commit()) {
            "Could not save chosen apps"
        }
    }

    fun isDefaultHome(): Boolean {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val roles = appContext.getSystemService(RoleManager::class.java)
            if (roles != null) return roles.isRoleHeld(RoleManager.ROLE_HOME)
        }
        val resolved = appContext.packageManager.resolveActivity(
            Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME),
            PackageManager.MATCH_DEFAULT_ONLY,
        )
        return resolved?.activityInfo?.packageName == appContext.packageName
    }

    fun createChooseHomeIntent(): Intent {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val roles = appContext.getSystemService(RoleManager::class.java)
            if (roles != null && roles.isRoleAvailable(RoleManager.ROLE_HOME) && !roles.isRoleHeld(RoleManager.ROLE_HOME)) {
                return roles.createRequestRoleIntent(RoleManager.ROLE_HOME)
            }
        }
        return Intent(Settings.ACTION_HOME_SETTINGS)
    }

    fun createLaunchIntent(id: String): Intent {
        val component = requireNotNull(ComponentName.unflattenFromString(id)) { "App is no longer available" }
        return Intent(Intent.ACTION_MAIN)
            .addCategory(Intent.CATEGORY_LAUNCHER)
            .setComponent(component)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_RESET_TASK_IF_NEEDED)
    }

    companion object {
        const val MAX_FAVORITES = 5
        private const val PREFS_NAME = "launcher"
        private const val KEY_FAVORITES = "favorites"
        private const val CACHE_TTL_MS = 300_000L
    }
}
