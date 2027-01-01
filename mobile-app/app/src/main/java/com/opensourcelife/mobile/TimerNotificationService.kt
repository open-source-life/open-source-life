package com.opensourcelife.mobile

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.graphics.Color
import android.os.Build
import android.os.Bundle
import android.os.IBinder
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import androidx.core.graphics.ColorUtils
import java.time.Instant
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

/**
 * Always-active Toggl-style foreground stopwatch notification synced in real time
 * with the paired Open Source Life server (macOS, tablet, web, and phone).
 */
class TimerNotificationService : Service() {
    private val actions = Executors.newSingleThreadExecutor()
    private val sseExecutor = Executors.newSingleThreadExecutor()
    private val alive = AtomicBoolean(true)
    private val currentState = AtomicReference(TimerState())
    private val activeClient = AtomicReference<TimerSyncClient?>(null)
    private val activeSnapshot = AtomicReference<ConnectionSnapshot?>(null)
    private val sseRunning = AtomicBoolean(false)

    override fun onCreate() {
        super.onCreate()
        activeService = this
        ensureChannel(this)
        AgentPingController.ensureChannel(this)
        currentState.set(WidgetStateStore(this).loadTimer())
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val action = intent?.action ?: ACTION_SYNC
        if (action == ACTION_STOP_SERVICE || ((action == ACTION_SYNC || action == ACTION_REPOST) && !isEnabled(this))) {
            shutdownService()
            return START_NOT_STICKY
        }

        val config = ServerConfig(this)
        val localReady = config.useLocalNode && LocalNodeManager.isAvailable(this)
        if (!config.paired && !localReady) {
            shutdownService()
            return START_NOT_STICKY
        }

        // Always enter foreground immediately with the latest known state.
        if (!promoteForeground(currentState.get())) {
            shutdownService()
            return START_NOT_STICKY
        }
        if (localReady) {
            actions.execute {
                runCatching { LocalNodeManager.ensureRunning(this) }
                ensureSseWatcher()
            }
        } else {
            ensureSseWatcher()
        }

        when (action) {
            ACTION_START -> handleStart(continueLast = false)
            ACTION_CONTINUE -> handleStart(continueLast = true)
            ACTION_STOP -> handleStop()
            ACTION_REPOST -> Unit
            else -> handleRefresh()
        }
        return START_STICKY
    }

    override fun onTaskRemoved(rootIntent: Intent?) {
        super.onTaskRemoved(rootIntent)
        if (!alive.get() || !isEnabled(this) || !canPostNotifications(this)) return
        val config = ServerConfig(this)
        val ready = config.paired || (config.useLocalNode && LocalNodeManager.isAvailable(this))
        if (ready) {
            promoteForeground(currentState.get())
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onDestroy() {
        if (activeService === this) activeService = null
        alive.set(false)
        sseActiveFlag.set(false)
        activeClient.getAndSet(null)?.disconnectStream()
        actions.shutdownNow()
        sseExecutor.shutdownNow()
        super.onDestroy()
    }

    private fun shutdownService() {
        if (activeService === this) activeService = null
        alive.set(false)
        activeClient.getAndSet(null)?.disconnectStream()
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    internal fun repostForegroundNotification(): Boolean {
        if (!alive.get() || !isEnabled(this) || !canPostNotifications(this)) return false
        return promoteForeground(currentState.get())
    }

    internal fun applyLocalState(state: TimerState) {
        currentState.set(state)
        resetRepostGuard()
        if (!alive.get() || !isEnabled(this) || !canPostNotifications(this)) return
        promoteForeground(state)
    }

    private fun promoteForeground(state: TimerState): Boolean {
        ensureChannel(this)
        val notification = buildNotification(this, state)
        val fgType = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
        } else {
            0
        }
        return runCatching {
            ServiceCompat.startForeground(this, NOTIFICATION_ID, notification, fgType)
            true
        }.getOrElse {
            // If the OS temporarily blocks FGS promotion (e.g. background restart on Android 15+),
            // keep the tracking notification visible via NotificationManager instead of crashing.
            if (canPostNotifications(this)) {
                runCatching {
                    getSystemService(NotificationManager::class.java)?.notify(NOTIFICATION_ID, notification)
                }
            }
            false
        }
    }

    private fun updateNotification(state: TimerState) {
        currentState.set(state)
        resetRepostGuard()
        WidgetStateStore(this).saveTimer(state)
        LiveSyncBus.publishTimer(state)
        StopwatchWidgetProvider.updateAll(this, state, paired = ServerConfig(this).paired)
        if (!alive.get() || !canPostNotifications(this)) return
        promoteForeground(state)
    }

    private fun handleHypothesisRefresh() {
        actions.execute {
            val config = ServerConfig(this)
            val snap = config.snapshot()
            val token = if (config.paired) snap.token else ""
            runCatching {
                HypothesisSyncClient(snap.origin, token).fetchState()
            }.onSuccess { state ->
                if (state != null) {
                    WidgetStateStore(this).saveHypothesis(state)
                    LiveSyncBus.publishHypothesis(state)
                    HypothesisWidgetProvider.updateAll(this, state)
                }
            }
        }
    }

    private fun handleDevicePingsRefresh() {
        actions.execute {
            val config = ServerConfig(this)
            if (!ensureConnectedConfig(config)) return@execute
            val snap = config.snapshot()
            if (snap.token.isBlank()) return@execute
            runCatching {
                AgentPingClient(snap.origin, snap.token).fetchActivePings()
            }.onSuccess { res ->
                if (config.isCurrent(snap)) {
                    val names = AgentPingController.deviceNameCandidates(this, res.nodeId, res.nodeName)
                    AgentPingController.syncActivePings(this, res.items, names)
                }
            }
        }
    }

    private fun handleMoodRefresh() {
        actions.execute {
            val config = ServerConfig(this)
            if (!ensureConnectedConfig(config)) return@execute
            val snap = config.snapshot()
            if (snap.token.isBlank()) return@execute
            runCatching {
                TimerSyncClient(snap.origin, snap.token).fetchLatestMood()
            }.onSuccess { mood ->
                if (config.isCurrent(snap)) {
                    WidgetStateStore(this).saveLatestMood(mood)
                    LiveSyncBus.publishMood(mood)
                }
            }
        }
    }

    private fun ensureConnectedConfig(config: ServerConfig): Boolean {
        if (config.useLocalNode && LocalNodeManager.isAvailable(this)) {
            if (!LocalNodeManager.isRunning() || !config.paired) {
                runCatching { LocalNodeManager.ensureRunning(this) }
            }
        }
        return config.paired
    }

    private fun handleRefresh() {
        actions.execute {
            val config = ServerConfig(this)
            if (!ensureConnectedConfig(config)) {
                if (!config.useLocalNode || !LocalNodeManager.isAvailable(this)) {
                    shutdownService()
                }
                return@execute
            }
            val snap = config.snapshot()
            if (snap.token.isBlank()) return@execute
            runCatching {
                TimerSyncClient(snap.origin, snap.token).fetchState()
            }.onSuccess { state ->
                if (config.isCurrent(snap)) updateNotification(state)
            }
        }
    }

    private fun handleStart(continueLast: Boolean) {
        actions.execute {
            val config = ServerConfig(this)
            if (!ensureConnectedConfig(config)) {
                if (!config.useLocalNode || !LocalNodeManager.isAvailable(this)) {
                    shutdownService()
                }
                return@execute
            }
            val snap = config.snapshot()
            if (snap.token.isBlank()) return@execute
            val prev = currentState.get()
            val seed = if (continueLast) prev.latest else null
            val now = Instant.now()
            val optimistic = TimerEntry(
                id = "pending",
                revision = "",
                title = seed?.title.orEmpty(),
                project = seed?.project.orEmpty(),
                projectColor = seed?.projectColor.orEmpty(),
                startEpochMs = now.toEpochMilli(),
                endEpochMs = null,
            )
            updateNotification(prev.copy(running = optimistic))

            val client = TimerSyncClient(snap.origin, snap.token)
            runCatching {
                client.startTimer(
                    deviceId = config.deviceId,
                    title = optimistic.title,
                    project = optimistic.project,
                    projectColor = optimistic.projectColor,
                    now = now,
                )
                client.fetchState()
            }.onSuccess { state ->
                if (config.isCurrent(snap)) updateNotification(state)
            }.onFailure {
                // Re-sync actual server state if optimistic write failed.
                runCatching { client.fetchState() }.onSuccess { updateNotification(it) }
            }
        }
    }

    private fun handleStop() {
        actions.execute {
            val config = ServerConfig(this)
            if (!ensureConnectedConfig(config)) {
                if (!config.useLocalNode || !LocalNodeManager.isAvailable(this)) {
                    shutdownService()
                }
                return@execute
            }
            val snap = config.snapshot()
            if (snap.token.isBlank()) return@execute
            val prev = currentState.get()
            val running = prev.running
            val nowMs = System.currentTimeMillis()
            val optimisticLatest = running?.let {
                if (it.displayLabel.isNotBlank()) it.copy(endEpochMs = nowMs) else prev.latest
            } ?: prev.latest
            updateNotification(
                TimerState(
                    running = null,
                    latest = optimisticLatest,
                    todayCompletedMs = prev.todayTotalMs(nowMs),
                    recentEntries = prev.recentEntries,
                ),
            )

            val client = TimerSyncClient(snap.origin, snap.token)
            runCatching {
                client.stopTimer(config.deviceId, running)
            }.onSuccess { state ->
                if (config.isCurrent(snap)) updateNotification(state)
            }.onFailure {
                runCatching { client.fetchState() }.onSuccess { updateNotification(it) }
            }
        }
    }

    private fun ensureSseWatcher() {
        if (!sseRunning.compareAndSet(false, true)) {
            val currentSnap = runCatching { ServerConfig(this).snapshot() }.getOrNull()
            val watching = activeSnapshot.get()
            if (currentSnap != null && watching != null && currentSnap != watching) {
                activeClient.get()?.disconnectStream()
            }
            return
        }
        sseActiveFlag.set(true)
        sseExecutor.execute {
            var backoffMs = 2_000L
            try {
                while (alive.get()) {
                    val config = ServerConfig(this)
                    if (!ensureConnectedConfig(config)) {
                        if (!config.useLocalNode || !LocalNodeManager.isAvailable(this)) break
                        try {
                            Thread.sleep(backoffMs)
                        } catch (_: InterruptedException) {
                            break
                        }
                        backoffMs = minOf(backoffMs * 2, 30_000L)
                        continue
                    }
                    val snap = config.snapshot()
                    if (snap.token.isBlank()) break

                    val client = TimerSyncClient(snap.origin, snap.token)
                    activeClient.set(client)
                    activeSnapshot.set(snap)
                    var cleanExit = false
                    try {
                        // Refresh immediately upon (re)connecting so we never stay stale.
                        runCatching { client.fetchState() }.onSuccess { state ->
                            if (config.isCurrent(snap)) updateNotification(state)
                        }
                        handleHypothesisRefresh()
                        handleDevicePingsRefresh()
                        handleMoodRefresh()
                        backoffMs = 2_000L
                        client.watchWidgetEvents(shouldContinue = { alive.get() && config.isCurrent(snap) }) { kind ->
                            when (kind) {
                                WatchEventKind.TIME_ENTRIES -> handleRefresh()
                                WatchEventKind.HYPOTHESES -> handleHypothesisRefresh()
                                WatchEventKind.DEVICE_PINGS -> handleDevicePingsRefresh()
                                WatchEventKind.MOOD -> handleMoodRefresh()
                            }
                        }
                        cleanExit = true
                    } catch (_: Exception) {
                        // Back off cleanly when offline or server restarts.
                    } finally {
                        activeClient.compareAndSet(client, null)
                        activeSnapshot.compareAndSet(snap, null)
                    }

                    if (!alive.get()) break
                    if (cleanExit && !config.isCurrent(snap)) continue
                    val sleepMs = if (cleanExit) 250L else backoffMs
                    try {
                        Thread.sleep(sleepMs)
                    } catch (_: InterruptedException) {
                        break
                    }
                    if (!cleanExit) {
                        backoffMs = minOf(backoffMs * 2, 30_000L)
                    }
                }
            } finally {
                sseRunning.set(false)
                sseActiveFlag.set(false)
            }
        }
    }

    companion object {
        private val sseActiveFlag = AtomicBoolean(false)
        @Volatile private var activeService: TimerNotificationService? = null
        private val repostLock = Any()
        private var repostWindowStartMs = 0L
        private var repostCountInWindow = 0
        private const val REPOST_WINDOW_MS = 10_000L
        private const val MAX_REPOSTS_PER_WINDOW = 5
        private const val MIN_PILL_CONTRAST = 4.5

        fun isSseActive(): Boolean = sseActiveFlag.get()

        internal fun resetRepostGuard() {
            synchronized(repostLock) {
                repostWindowStartMs = 0L
                repostCountInWindow = 0
            }
        }

        internal fun allowRepost(nowMs: Long = System.currentTimeMillis()): Boolean {
            synchronized(repostLock) {
                if (repostWindowStartMs == 0L || nowMs - repostWindowStartMs > REPOST_WINDOW_MS) {
                    repostWindowStartMs = nowMs
                    repostCountInWindow = 1
                    return true
                }
                if (repostCountInWindow >= MAX_REPOSTS_PER_WINDOW) return false
                repostCountInWindow++
                return true
            }
        }

        fun notifyLocalTimerUpdate(context: Context, state: TimerState) {
            val runningService = activeService
            if (runningService != null) {
                runningService.applyLocalState(state)
                return
            }
            if (!isEnabled(context) || !canPostNotifications(context)) return
            ensureChannel(context)
            resetRepostGuard()
            context.getSystemService(NotificationManager::class.java)
                ?.notify(NOTIFICATION_ID, buildNotification(context, state))
        }

        const val CHANNEL_ID = "stopwatch_live_status"
        private const val LEGACY_CHANNEL_ID = "stopwatch_status"
        const val EXTRA_REQUEST_PROMOTED_ONGOING = "android.requestPromotedOngoing"
        const val NOTIFICATION_ID = 1001
        const val ACTION_SYNC = "com.opensourcelife.mobile.timer.SYNC"
        const val ACTION_REPOST = "com.opensourcelife.mobile.timer.REPOST"
        const val ACTION_NOTIFICATION_DISMISSED = "com.opensourcelife.mobile.timer.DISMISSED"
        const val ACTION_START = "com.opensourcelife.mobile.timer.START"
        const val ACTION_CONTINUE = "com.opensourcelife.mobile.timer.CONTINUE"
        const val ACTION_STOP = "com.opensourcelife.mobile.timer.STOP"
        const val ACTION_STOP_SERVICE = "com.opensourcelife.mobile.timer.STOP_SERVICE"
        const val EXTRA_OPEN_PATH = "open_path"
        const val TIME_PANEL_PATH = "/?view=collection&stream=time_entries&focus=title"
        private const val PREFS_NAME = "timer_notification"
        private const val KEY_ENABLED = "enabled"

        fun isEnabled(context: Context): Boolean =
            context.applicationContext
                .getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                .getBoolean(KEY_ENABLED, true)

        fun setEnabled(context: Context, enabled: Boolean) {
            context.applicationContext
                .getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                .edit()
                .putBoolean(KEY_ENABLED, enabled)
                .commit()
        }

        fun canPostNotifications(context: Context): Boolean {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
            ) {
                return false
            }
            val manager = context.getSystemService(NotificationManager::class.java) ?: return true
            if (!manager.areNotificationsEnabled()) return false
            val channel = manager.getNotificationChannel(CHANNEL_ID)
            return channel == null || channel.importance != NotificationManager.IMPORTANCE_NONE
        }

        fun canPostPromotedNotifications(context: Context): Boolean {
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.BAKLAVA) return true
            val manager = context.getSystemService(NotificationManager::class.java) ?: return false
            return runCatching { manager.canPostPromotedNotifications() }.getOrDefault(false)
        }

        fun sync(context: Context) {
            if (!isEnabled(context)) return
            val config = ServerConfig(context)
            val ready = config.paired || (config.useLocalNode && LocalNodeManager.isAvailable(context))
            if (!ready || !canPostNotifications(context)) return
            val intent = Intent(context, TimerNotificationService::class.java).setAction(ACTION_SYNC)
            runCatching { ContextCompat.startForegroundService(context, intent) }
                .onFailure {
                    // Android 15+/One UI may block FGS start from BOOT_COMPLETED or MY_PACKAGE_REPLACED.
                    // Keep the tracking notification visible immediately; action buttons start the FGS.
                    postCachedNotification(context)
                }
        }

        fun postCachedNotification(context: Context): Boolean {
            if (!isEnabled(context) || !canPostNotifications(context)) return false
            val manager = context.getSystemService(NotificationManager::class.java) ?: return false
            ensureChannel(context)
            val state = WidgetStateStore(context).loadTimer()
            return runCatching {
                manager.notify(NOTIFICATION_ID, buildNotification(context, state))
                true
            }.getOrDefault(false)
        }

        fun repostIfEnabled(context: Context, nowMs: Long = System.currentTimeMillis()): Boolean {
            if (!isEnabled(context) || !canPostNotifications(context)) return false
            val config = ServerConfig(context)
            val ready = config.paired || (config.useLocalNode && LocalNodeManager.isAvailable(context))
            if (!ready) return false
            if (!allowRepost(nowMs)) return false
            val service = activeService
            if (service != null && service.repostForegroundNotification()) {
                return true
            }
            return postCachedNotification(context)
        }

        fun stop(context: Context) {
            val intent = Intent(context, TimerNotificationService::class.java).setAction(ACTION_STOP_SERVICE)
            runCatching { context.stopService(intent) }
            runCatching { context.getSystemService(NotificationManager::class.java)?.cancel(NOTIFICATION_ID) }
        }

        fun ensureChannel(context: Context) {
            val manager = context.getSystemService(NotificationManager::class.java) ?: return
            // Remove legacy IMPORTANCE_LOW channel that Android hides from the top status bar.
            manager.deleteNotificationChannel(LEGACY_CHANNEL_ID)
            val channel = NotificationChannel(
                CHANNEL_ID,
                context.getString(R.string.timer_channel_name),
                NotificationManager.IMPORTANCE_DEFAULT,
            ).apply {
                description = context.getString(R.string.timer_channel_desc)
                setShowBadge(false)
                setSound(null, null)
                enableVibration(false)
                enableLights(false)
                lockscreenVisibility = Notification.VISIBILITY_PUBLIC
            }
            manager.createNotificationChannel(channel)
        }

        internal fun ensurePillContrast(color: Int, fallback: Int): Int {
            val opaque = color or (0xFF shl 24)
            if (ColorUtils.calculateContrast(Color.WHITE, opaque) >= MIN_PILL_CONTRAST) {
                return opaque
            }
            val hsl = FloatArray(3)
            ColorUtils.colorToHSL(opaque, hsl)
            var lo = 0f
            var hi = hsl[2]
            repeat(12) {
                val mid = (lo + hi) * 0.5f
                hsl[2] = mid
                if (ColorUtils.calculateContrast(Color.WHITE, ColorUtils.HSLToColor(hsl)) >= MIN_PILL_CONTRAST) {
                    lo = mid
                } else {
                    hi = mid
                }
            }
            hsl[2] = lo
            val adjusted = ColorUtils.HSLToColor(hsl)
            return if (ColorUtils.calculateContrast(Color.WHITE, adjusted) >= MIN_PILL_CONTRAST) adjusted else fallback
        }

        private fun resolveAccentColor(context: Context, hex: String): Int {
            val fallback = context.getColor(R.color.timer_notification_accent)
            val clean = hex.trim()
            if (clean.length == 7 && clean.startsWith("#")) {
                runCatching {
                    return ensurePillContrast(Color.parseColor(clean), fallback)
                }
            }
            return fallback
        }

        fun buildNotification(
            context: Context,
            state: TimerState,
            nowMs: Long = System.currentTimeMillis(),
        ): Notification {
            val openIntent = MainActivity.createStandaloneIntent(context, TIME_PANEL_PATH)
            val contentPending = PendingIntent.getActivity(
                context,
                0,
                openIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )

            val todayMs = state.todayTotalMs(nowMs)
            val running = state.running
            if (running != null && Build.VERSION.SDK_INT >= Build.VERSION_CODES.CINNAMON_BUN) {
                return buildMetricStyleRunningNotification(
                    context = context,
                    running = running,
                    todayMs = todayMs,
                    nowMs = nowMs,
                    contentPending = contentPending,
                )
            }

            // Do not call setSilent(true): NotificationCompat maps it to GROUP_KEY_SILENT, which
            // demotes the notification into Samsung One UI's collapsed Silent section and can hide
            // it on the lock screen. The channel already has sound=null and vibration=false.
            val builder = NotificationCompat.Builder(context, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_stat_timer)
                .setOngoing(true)
                .setAutoCancel(false)
                .setOnlyAlertOnce(true)
                .setCategory(NotificationCompat.CATEGORY_STOPWATCH)
                .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
                .setPriority(NotificationCompat.PRIORITY_DEFAULT)
                .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
                .setContentIntent(contentPending)
                .setDeleteIntent(dismissActionIntent(context))

            if (todayMs > 0L) {
                builder.setSubText(
                    context.getString(
                        R.string.widget_stopwatch_today,
                        WidgetStateStore.formatDurationCompact(todayMs),
                    ),
                )
            }

            if (running != null) {
                val title = when {
                    running.title.isNotBlank() -> running.title
                    running.project.isNotBlank() -> running.project
                    else -> context.getString(R.string.timer_running)
                }
                val subtitle = when {
                    running.title.isNotBlank() && running.project.isNotBlank() -> running.project
                    running.title.isBlank() -> context.getString(R.string.timer_tap_to_name)
                    else -> context.getString(R.string.timer_running_sub)
                }
                // Clamp against slight cross-device clock skew so the live chronometer chip on
                // Android 16+/Samsung One UI 9.0 Now Bar never starts at a negative elapsed time.
                val startMs = minOf(running.startEpochMs, nowMs)
                builder
                    .setContentTitle(title)
                    .setContentText(subtitle)
                    .setColor(resolveAccentColor(context, running.projectColor))
                    .setUsesChronometer(true)
                    .setChronometerCountDown(false)
                    .setShowWhen(true)
                    .setWhen(startMs)
                    .addExtras(Bundle().apply { putBoolean(EXTRA_REQUEST_PROMOTED_ONGOING, true) })
                    .addAction(
                        0,
                        context.getString(R.string.timer_stop),
                        serviceActionIntent(context, ACTION_STOP, 1),
                    )
            } else {
                val lastLabel = state.latest?.displayLabel.orEmpty()
                val subtitle = if (lastLabel.isNotBlank()) {
                    context.getString(R.string.timer_last, lastLabel)
                } else {
                    context.getString(R.string.timer_idle_sub)
                }
                builder
                    .setContentTitle(context.getString(R.string.timer_idle))
                    .setContentText(subtitle)
                    .setColor(resolveAccentColor(context, ""))
                    .setUsesChronometer(false)
                    .setShowWhen(false)
                    .addExtras(Bundle().apply { putBoolean(EXTRA_REQUEST_PROMOTED_ONGOING, false) })
                    .addAction(
                        0,
                        context.getString(R.string.timer_start),
                        serviceActionIntent(context, ACTION_START, 2),
                    )
                if (lastLabel.isNotBlank()) {
                    builder.addAction(
                        0,
                        context.getString(R.string.timer_continue),
                        serviceActionIntent(context, ACTION_CONTINUE, 3),
                    )
                }
            }
            return builder.build().apply {
                flags = flags or Notification.FLAG_ONGOING_EVENT or Notification.FLAG_NO_CLEAR
            }
        }

        @androidx.annotation.RequiresApi(Build.VERSION_CODES.CINNAMON_BUN)
        private fun buildMetricStyleRunningNotification(
            context: Context,
            running: TimerEntry,
            todayMs: Long,
            nowMs: Long,
            contentPending: PendingIntent,
        ): Notification {
            val title = when {
                running.title.isNotBlank() -> running.title
                running.project.isNotBlank() -> running.project
                else -> context.getString(R.string.timer_running)
            }
            val subtitle = when {
                running.title.isNotBlank() && running.project.isNotBlank() -> running.project
                running.title.isBlank() -> context.getString(R.string.timer_tap_to_name)
                else -> context.getString(R.string.timer_running_sub)
            }
            val startMs = minOf(running.startEpochMs, nowMs)
            val style = Notification.MetricStyle()
                .addMetric(
                    Notification.Metric(
                        Notification.Metric.TimeDifference.forStopwatch(
                            Instant.ofEpochMilli(startMs),
                            Notification.Metric.TimeDifference.FORMAT_CHRONOMETER,
                        ),
                        context.getString(R.string.timer_metric_elapsed),
                    ),
                )
                .setCriticalMetric(0)
            if (todayMs > 0L) {
                style.addMetric(
                    Notification.Metric(
                        Notification.Metric.FixedText(WidgetStateStore.formatDurationCompact(todayMs)),
                        context.getString(R.string.timer_metric_today),
                    ),
                )
            }
            val stopAction = Notification.Action.Builder(
                null,
                context.getString(R.string.timer_stop),
                serviceActionIntent(context, ACTION_STOP, 1),
            ).build()
            return Notification.Builder(context, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_stat_timer)
                .setOngoing(true)
                .setAutoCancel(false)
                .setOnlyAlertOnce(true)
                .setCategory(Notification.CATEGORY_STOPWATCH)
                .setVisibility(Notification.VISIBILITY_PUBLIC)
                .setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE)
                .setContentIntent(contentPending)
                .setDeleteIntent(dismissActionIntent(context))
                .setContentTitle(title)
                .setContentText(subtitle)
                .setColor(resolveAccentColor(context, running.projectColor))
                .setUsesChronometer(true)
                .setChronometerCountDown(false)
                .setShowWhen(true)
                .setWhen(startMs)
                .setRequestPromotedOngoing(true)
                .setStyle(style)
                .addAction(stopAction)
                .build()
                .apply {
                    flags = flags or Notification.FLAG_ONGOING_EVENT or Notification.FLAG_NO_CLEAR
                }
        }

        private fun dismissActionIntent(context: Context): PendingIntent {
            val intent = Intent(context, TimerNotificationDismissReceiver::class.java)
                .setAction(ACTION_NOTIFICATION_DISMISSED)
                .setPackage(context.packageName)
            return PendingIntent.getBroadcast(
                context,
                4,
                intent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
        }

        private fun serviceActionIntent(context: Context, action: String, requestCode: Int): PendingIntent {
            val intent = Intent(context, TimerNotificationService::class.java).setAction(action)
            return PendingIntent.getForegroundService(
                context,
                requestCode,
                intent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
        }
    }
}

class TimerNotificationDismissReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == TimerNotificationService.ACTION_NOTIFICATION_DISMISSED) {
            TimerNotificationService.repostIfEnabled(context)
        }
    }
}

class TimerBootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == Intent.ACTION_BOOT_COMPLETED ||
            intent.action == Intent.ACTION_MY_PACKAGE_REPLACED
        ) {
            TimerNotificationService.sync(context)
            StopwatchWidgetProvider.updateAll(context)
            HypothesisWidgetProvider.requestRefresh(context)
        }
    }
}
