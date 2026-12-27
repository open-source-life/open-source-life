package com.opensourcelife.mobile

import android.app.AppOpsManager
import android.content.Context
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.content.pm.ResolveInfo
import android.os.Looper
import android.os.Process
import android.view.View
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.TextView
import androidx.recyclerview.widget.RecyclerView
import androidx.test.core.app.ApplicationProvider
import com.google.android.material.card.MaterialCardView
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowDialog
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.net.HttpURLConnection
import java.net.URL
import java.time.Instant
import java.time.ZoneOffset

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class LauncherTest {
    private lateinit var context: Context

    @Before fun setup() {
        context = ApplicationProvider.getApplicationContext()
        context.getSharedPreferences("launcher", Context.MODE_PRIVATE).edit().clear().commit()
        context.getSharedPreferences("connection", Context.MODE_PRIVATE).edit().clear().commit()
        context.getSharedPreferences("widget_state", Context.MODE_PRIVATE).edit().clear().commit()
    }

    private fun registerLauncherApps(vararg pairs: Pair<String, String>) {
        val pm = shadowOf(context.packageManager)
        val filter = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
        for ((id, label) in pairs) {
            val parts = id.split("/")
            val pkg = parts[0]
            val cls = parts[1]
            val info = ResolveInfo().apply {
                activityInfo = ActivityInfo().apply {
                    packageName = pkg
                    name = cls
                    exported = true
                }
                nonLocalizedLabel = label
            }
            pm.addResolveInfoForIntent(filter, info)
        }
    }

    @Test fun searchRequiresIntentionAndMatchesCaseInsensitively() {
        val apps = listOf(
            LaunchableApp("notes/Main", "Notes"),
            LaunchableApp("social/Main", "Social"),
        )
        assertTrue(searchApps(apps, "").isEmpty())
        assertTrue(searchApps(apps, "   ").isEmpty())
        assertEquals("notes/Main", searchApps(apps, " NOTE ").single().id)
    }

    @Test fun favoritesEnforceMaxFiveAndPreserveOrder() {
        val repo = LauncherRepository(context)
        val apps = (0..5).map { LaunchableApp("pkg$it/Main", "App $it") }
        repo.saveFavorites(listOf("pkg2/Main", "pkg0/Main", "pkg1/Main"), apps)
        assertEquals(listOf("pkg2/Main", "pkg0/Main", "pkg1/Main"), repo.loadAvailableFavorites(apps))

        // Unavailable apps are pruned automatically when reading against catalog.
        assertEquals(
            listOf("pkg2/Main", "pkg1/Main"),
            repo.loadAvailableFavorites(apps.filterNot { it.id == "pkg0/Main" }),
        )

        // More than 5 favorites throws IllegalArgumentException.
        assertThrows(IllegalArgumentException::class.java) {
            repo.saveFavorites(apps.map { it.id }, apps)
        }
    }

    @Test fun launcherShowsChosenAppsAndUpdatesStopwatchAndHypothesisInRealTime() {
        registerLauncherApps(
            "com.example.notes/com.example.notes.Main" to "Notes",
            "com.example.social/com.example.social.Main" to "Social",
        )
        val repo = LauncherRepository(context)
        repo.saveFavorites(listOf("com.example.notes/com.example.notes.Main"))

        // Mark as paired with a fixture token so stopwatch shows interactive Start/Stop UI.
        context.getSharedPreferences("connection", Context.MODE_PRIVATE)
            .edit().putString("token", "fixture").commit()

        val controller = Robolectric.buildActivity(LauncherActivity::class.java).setup()
        try {
            val activity = controller.get()
            // Wait for background loadLauncherState to post back to main looper.
            Thread.sleep(150)
            shadowOf(Looper.getMainLooper()).idle()

            val list = activity.findViewById<RecyclerView>(R.id.favorites_list)
            assertEquals(1, list.adapter?.itemCount)
            assertEquals(View.GONE, activity.findViewById<View>(R.id.btn_choose_apps).visibility)

            // Idle stopwatch state initially.
            assertEquals("Start", activity.findViewById<TextView>(R.id.btn_stopwatch_primary).text.toString())
            assertEquals(View.GONE, activity.findViewById<View>(R.id.btn_stopwatch_secondary).visibility)

            // Publish a realtime running timer over LiveSyncBus -> UI updates immediately.
            val startMs = System.currentTimeMillis() - 65_000L
            val running = TimerEntry("t1", "r1", "Deep work", "OSL", "#0056d2", startMs, null)
            LiveSyncBus.publishTimer(TimerState(running = running, todayCompletedMs = 3_600_000L))
            shadowOf(Looper.getMainLooper()).idle()

            assertEquals("Stop", activity.findViewById<TextView>(R.id.btn_stopwatch_primary).text.toString())
            assertEquals("Edit", activity.findViewById<TextView>(R.id.btn_stopwatch_secondary).text.toString())
            assertEquals(View.VISIBLE, activity.findViewById<View>(R.id.btn_stopwatch_secondary).visibility)
            assertEquals("Deep work · OSL", activity.findViewById<TextView>(R.id.stopwatch_label).text.toString())
            assertTrue(activity.findViewById<TextView>(R.id.stopwatch_clock).text.toString().startsWith("0:01:"))

            // Tapping the stopwatch card opens the edit dialog with focus immediately on the Title field.
            activity.findViewById<View>(R.id.stopwatch_body).performClick()
            shadowOf(Looper.getMainLooper()).idle()
            val editDialog = ShadowDialog.getLatestDialog()
            assertNotNull(editDialog)
            val titleInput = editDialog!!.findViewById<EditText>(R.id.timer_title_input)
            assertNotNull(titleInput)
            assertTrue(titleInput.isFocused)
            assertEquals("Deep work", titleInput.text.toString())
            assertEquals("Deep work".length, titleInput.selectionEnd)
            editDialog.dismiss()
            shadowOf(Looper.getMainLooper()).idle()

            // Publish a realtime hypothesis over LiveSyncBus -> compact strip appears.
            val hyp = HypothesisState(
                label = "This week’s hypothesis",
                weekId = "2026-w52",
                dateRange = "Dec 21–27",
                title = "Morning Focus Block",
                hypothesis = "Start study before opening chat.",
                status = "Testing",
                todayIndex = 6,
                primaryMetric = HypothesisMetricSummary(
                    key = "study",
                    name = "Study",
                    unit = "s",
                    summary = "sum",
                    summaryLabel = "total",
                    value = 7200.0,
                    formattedValue = "2h",
                    daysMet = 4,
                    goalDays = 6,
                    formattedGoal = "2h",
                    formattedTarget = "",
                    dayLabels = listOf("Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"),
                    dayStates = listOf(
                        DayStatus.MET, DayStatus.MET, DayStatus.MET, DayStatus.MET,
                        DayStatus.MISSED, DayStatus.UNRECORDED, DayStatus.REST,
                    ),
                ),
                secondaryMetric = null,
            )
            LiveSyncBus.publishHypothesis(hyp)
            shadowOf(Looper.getMainLooper()).idle()

            assertEquals(View.VISIBLE, activity.findViewById<View>(R.id.hypothesis_strip).visibility)
            assertEquals("Morning Focus Block", activity.findViewById<TextView>(R.id.hyp_title).text.toString())
            assertEquals("4/6 days", activity.findViewById<TextView>(R.id.hyp_progress).text.toString())

            // Clicking Archive opens MainActivity.
            activity.findViewById<View>(R.id.btn_archive).performClick()
            val started = shadowOf(activity).nextStartedActivity
            assertEquals(MainActivity::class.java.name, started.component?.className)
        } finally {
            controller.pause().stop().destroy()
        }
    }

    @Test fun appSearchIsEmptyUntilTypedAndShowsUsageAccessPrompt() {
        registerLauncherApps(
            "com.example.notes/com.example.notes.Main" to "Notes",
            "com.example.social/com.example.social.Main" to "Social",
        )
        val appOps = context.getSystemService(AppOpsManager::class.java)
        shadowOf(appOps).setMode(
            AppOpsManager.OPSTR_GET_USAGE_STATS,
            Process.myUid(),
            context.packageName,
            AppOpsManager.MODE_IGNORED,
        )
        val controller = Robolectric.buildActivity(
            AppSearchActivity::class.java,
            Intent(context, AppSearchActivity::class.java).putExtra(AppSearchActivity.EXTRA_CHOOSING, false),
        ).setup()
        try {
            val activity = controller.get()
            repeat(5) {
                Thread.sleep(50)
                shadowOf(Looper.getMainLooper()).idle()
            }

            val list = activity.findViewById<RecyclerView>(R.id.search_list)
            assertEquals(0, list.adapter?.itemCount)
            assertEquals(View.VISIBLE, activity.findViewById<View>(R.id.search_empty).visibility)

            activity.findViewById<EditText>(R.id.search_input).setText("soc")
            shadowOf(Looper.getMainLooper()).idle()

            assertEquals(1, list.adapter?.itemCount)
            assertEquals(View.GONE, activity.findViewById<View>(R.id.search_empty).visibility)
            assertEquals(View.VISIBLE, activity.findViewById<View>(R.id.btn_usage_access).visibility)
        } finally {
            controller.pause().stop().destroy()
            shadowOf(Looper.getMainLooper()).idle()
        }
    }

    @Test fun launcherUsesMaterial3ExpressiveRolesInLightAndDarkMode() {
        assertLauncherM3Roles()
    }

    @Test @Config(qualifiers = "w360dp-h640dp-night")
    fun launcherUsesMaterial3ExpressiveRolesInDarkMode() {
        assertLauncherM3Roles()
    }

    private fun assertLauncherM3Roles() {
        context.getSharedPreferences("connection", Context.MODE_PRIVATE)
            .edit().putString("token", "fixture").commit()

        val launcherController = Robolectric.buildActivity(LauncherActivity::class.java).setup()
        try {
            val activity = launcherController.get()
            shadowOf(Looper.getMainLooper()).idle()

            val card = activity.findViewById<MaterialCardView>(R.id.stopwatch_card)
            val hypothesisCard = activity.findViewById<MaterialCardView>(R.id.hypothesis_strip)
            val recordCard = activity.findViewById<MaterialCardView>(R.id.record_card)
            val recordButton = activity.findViewById<MaterialCardView>(R.id.btn_record)
            val clock = activity.findViewById<TextView>(R.id.stopwatch_clock)
            assertEquals(activity.getColor(R.color.container), card.cardBackgroundColor.defaultColor)
            assertEquals(activity.getColor(R.color.on_surface), clock.currentTextColor)
            // Material 3 Expressive: borderless tonal surfaces, zero strokes across all launcher cards.
            assertEquals(0, card.strokeWidth)
            assertEquals(0, hypothesisCard.strokeWidth)
            assertEquals(0, recordCard.strokeWidth)
            assertEquals(0, recordButton.strokeWidth)

            val running = TimerEntry("t1", "r1", "Focus", "OSL", "#0056d2", System.currentTimeMillis() - 10_000L, null)
            LiveSyncBus.publishTimer(TimerState(running = running))
            shadowOf(Looper.getMainLooper()).idle()

            assertEquals(activity.getColor(R.color.primary_container), card.cardBackgroundColor.defaultColor)
            assertEquals(activity.getColor(R.color.on_primary_container), clock.currentTextColor)
            assertEquals(0, card.strokeWidth)
        } finally {
            launcherController.pause().stop().destroy()
        }

        val settingsController = Robolectric.buildActivity(LauncherSettingsActivity::class.java).setup()
        try {
            val settings = settingsController.get()
            val row = settings.findViewById<MaterialCardView>(R.id.row_choose_apps)
            assertEquals(settings.getColor(R.color.container), row.cardBackgroundColor.defaultColor)
            assertEquals(0, row.strokeWidth)
        } finally {
            settingsController.pause().stop().destroy()
        }
    }

    @Test fun standaloneAppAndHomeLauncherAreSeparateEntryPoints() {
        val pm = context.packageManager
        val appIntent = Intent(Intent.ACTION_MAIN)
            .addCategory(Intent.CATEGORY_LAUNCHER)
            .setPackage(context.packageName)
        val appTargets = pm.queryIntentActivities(appIntent, 0)
            .map { it.activityInfo.name }
        assertEquals(listOf(MainActivity::class.java.name), appTargets)

        val homeIntent = Intent(Intent.ACTION_MAIN)
            .addCategory(Intent.CATEGORY_HOME)
            .setPackage(context.packageName)
        val homeTargets = pm.queryIntentActivities(homeIntent, PackageManager.MATCH_DEFAULT_ONLY)
            .map { it.activityInfo.name }
        assertEquals(listOf(LauncherActivity::class.java.name), homeTargets)
    }

    @Test fun pendingMediaQueueUploadsToUniversalWikiEndpointAndRetriesOnFailure() {
        val dir = File(context.cacheDir, "test-media-queue-${System.nanoTime()}").apply { mkdirs() }
        try {
            val queue = PendingMediaQueue(dir)
            val tmp = File(dir, "capture.m4a.tmp").apply { writeBytes("audio-bytes".toByteArray()) }
            val queued = queue.enqueue(tmp, CaptureMode.AUDIO, Instant.parse("2026-12-27T11:30:45Z"))
            assertTrue(queued.name.startsWith("recording-"))
            assertTrue(queued.name.endsWith(".m4a"))
            assertEquals(1, queue.pendingFiles().size)

            // First attempt fails -> recording stays safely queued on disk.
            val failClient = ServerClient("https://example.test", "tok") { url ->
                object : HttpURLConnection(url) {
                    override fun connect() {}
                    override fun disconnect() {}
                    override fun usingProxy() = false
                    override fun getResponseCode() = 503
                    override fun getOutputStream() = ByteArrayOutputStream()
                    override fun getInputStream() = ByteArrayInputStream(ByteArray(0))
                }
            }
            val failed = queue.flush(failClient)
            assertEquals(0, failed.uploaded)
            assertEquals(1, failed.remaining)

            // Second attempt succeeds -> PUT /api/v1/wiki/file?path=media/... and cleans up local queue.
            var seenMethod = ""
            var seenPath = ""
            var seenAuth = ""
            var seenType = ""
            val uploadedBytes = ByteArrayOutputStream()
            val okClient = ServerClient("https://example.test", "tok") { url ->
                seenPath = url.path + "?" + url.query
                object : HttpURLConnection(url) {
                    override fun connect() {}
                    override fun disconnect() {}
                    override fun usingProxy() = false
                    override fun getResponseCode(): Int {
                        seenMethod = requestMethod
                        seenAuth = getRequestProperty("Authorization").orEmpty()
                        seenType = getRequestProperty("Content-Type").orEmpty()
                        return 200
                    }
                    override fun getOutputStream() = uploadedBytes
                    override fun getInputStream() = ByteArrayInputStream("""{"file":{"name":"${queued.name}"}}""".toByteArray())
                }
            }
            val ok = queue.flush(okClient)
            assertEquals(1, ok.uploaded)
            assertEquals(0, ok.remaining)
            assertEquals("PUT", seenMethod)
            assertEquals("/api/v1/wiki/file?path=media%2F${queued.name}", seenPath)
            assertEquals("Bearer tok", seenAuth)
            assertEquals("audio/mp4", seenType)
            assertEquals("audio-bytes", uploadedBytes.toString("UTF-8"))
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test fun recordingFilenamesFormatAudioVideoAndElapsedDuration() {
        val ts = Instant.parse("2026-12-27T09:05:03Z")
        assertEquals("recording-2026-12-27-09-05-03.m4a", RecordingFilenames.create(CaptureMode.AUDIO, ts, ZoneOffset.UTC))
        assertEquals("recording-2026-12-27-09-05-03.mp4", RecordingFilenames.create(CaptureMode.VIDEO, ts, ZoneOffset.UTC))
        assertEquals("audio/mp4", RecordingFilenames.contentTypeFor("recording-1.m4a"))
        assertEquals("video/mp4", RecordingFilenames.contentTypeFor("recording-1.mp4"))
        assertEquals("1:05", RecordingFilenames.formatDuration(65_400L))
    }

    @Test fun launcherResponsiveSpecCoversPhoneAndTabletOrientations() {
        val phone = computeLauncherLayoutSpec(widthDp = 412, heightDp = 915)
        assertFalse(phone.twoPane)
        assertNull(phone.bodyMaxWidthDp)

        val tabletPortrait = computeLauncherLayoutSpec(widthDp = 800, heightDp = 1280)
        assertFalse(tabletPortrait.twoPane)
        assertEquals(560, tabletPortrait.bodyMaxWidthDp)

        val tabletLandscape = computeLauncherLayoutSpec(widthDp = 1280, heightDp = 800)
        assertTrue(tabletLandscape.twoPane)
        assertEquals(1040, tabletLandscape.bodyMaxWidthDp)
        assertEquals(460, tabletLandscape.cardsPaneWidthDp)
    }

    @Test @Config(qualifiers = "w800dp-h1280dp")
    fun launcherPortraitTabletCentersSingleColumn() {
        val controller = Robolectric.buildActivity(LauncherActivity::class.java).setup()
        try {
            val activity = controller.get()
            val body = activity.findViewById<LinearLayout>(R.id.launcher_body)
            assertEquals(LinearLayout.VERTICAL, body.orientation)
            assertEquals(activity.dpToPx(560), body.layoutParams.width)
            assertSame(body, activity.findViewById<View>(R.id.hypothesis_strip).parent)
        } finally {
            controller.pause().stop().destroy()
        }
    }

    @Test @Config(qualifiers = "w1280dp-h800dp-land")
    fun launcherLandscapeTabletUsesTwoPaneLayout() {
        val controller = Robolectric.buildActivity(LauncherActivity::class.java).setup()
        try {
            val activity = controller.get()
            val body = activity.findViewById<LinearLayout>(R.id.launcher_body)
            val cardsPane = activity.findViewById<LinearLayout>(R.id.launcher_cards_pane)
            assertEquals(LinearLayout.HORIZONTAL, body.orientation)
            assertEquals(activity.dpToPx(1040), body.layoutParams.width)
            assertSame(cardsPane, activity.findViewById<View>(R.id.hypothesis_strip).parent)
        } finally {
            controller.pause().stop().destroy()
        }
    }
}
