package com.opensourcelife.mobile

import android.app.AppOpsManager
import android.content.Context
import android.content.Intent
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.content.pm.ResolveInfo
import android.graphics.RectF
import android.hardware.camera2.CameraCharacteristics
import android.os.Looper
import android.os.Process
import android.view.OrientationEventListener
import android.view.Surface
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
import org.robolectric.shadows.ShadowPopupMenu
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

            // Idle stopwatch state initially with recent activity quick-launch buttons (no generic Continue button).
            val sleepEndMs = System.currentTimeMillis() - 18 * 60_000L
            val sleepEntry = TimerEntry("t-sleep", "r0", "Sleep", "Health", "#036c4a", sleepEndMs - 3_600_000L, sleepEndMs)
            val walkEntry = TimerEntry("t-walk", "r-1", "Walk", "", "", sleepEndMs - 7_200_000L, sleepEndMs - 5_400_000L)
            LiveSyncBus.publishTimer(
                TimerState(
                    running = null,
                    latest = sleepEntry,
                    todayCompletedMs = 3_600_000L,
                    recentEntries = listOf(sleepEntry, walkEntry),
                ),
            )
            shadowOf(Looper.getMainLooper()).idle()

            assertEquals("Start", activity.findViewById<View>(R.id.btn_stopwatch_primary).contentDescription.toString())
            assertEquals(View.GONE, activity.findViewById<View>(R.id.stopwatch_dot).visibility)
            assertEquals(View.GONE, activity.findViewById<View>(R.id.stopwatch_label).visibility)
            val recentsRow = activity.findViewById<LinearLayout>(R.id.stopwatch_recents_row)
            assertEquals(2, recentsRow.childCount)
            assertEquals("Sleep", (recentsRow.getChildAt(0) as TextView).text.toString())
            assertEquals("Walk", (recentsRow.getChildAt(1) as TextView).text.toString())

            // Holding a recent activity button opens the start-earlier menu with Last end and -5m.
            assertTrue(recentsRow.getChildAt(1).performLongClick())
            shadowOf(Looper.getMainLooper()).idle()
            val startMenu = ShadowPopupMenu.getLatestPopupMenu()
            assertNotNull(startMenu)
            assertNotNull(startMenu!!.menu.findItem(TimerTimeControl.MENU_ID_NOW))
            assertNotNull(startMenu.menu.findItem(TimerTimeControl.MENU_ID_LAST_END))
            assertNotNull(startMenu.menu.findItem(5))
            startMenu.dismiss()
            shadowOf(Looper.getMainLooper()).idle()

            // Publish a realtime running timer over LiveSyncBus -> UI updates immediately.
            val startMs = System.currentTimeMillis() - 65_000L
            val running = TimerEntry("t1", "r1", "Deep work", "OSL", "#0056d2", startMs, null)
            LiveSyncBus.publishTimer(
                TimerState(
                    running = running,
                    latest = sleepEntry,
                    todayCompletedMs = 3_600_000L,
                    recentEntries = listOf(sleepEntry, walkEntry),
                ),
            )
            shadowOf(Looper.getMainLooper()).idle()

            assertEquals("Stop", activity.findViewById<View>(R.id.btn_stopwatch_primary).contentDescription.toString())
            assertEquals(View.VISIBLE, activity.findViewById<View>(R.id.stopwatch_dot).visibility)
            assertEquals(View.VISIBLE, activity.findViewById<View>(R.id.stopwatch_label).visibility)
            assertEquals("Deep work · OSL", activity.findViewById<TextView>(R.id.stopwatch_label).text.toString())
            assertTrue(activity.findViewById<TextView>(R.id.stopwatch_clock).text.toString().startsWith("0:01:"))

            // Long-pressing Stop opens the finish-earlier menu with offsets bounded by timer start.
            val longStartMs = System.currentTimeMillis() - 12 * 60_000L
            LiveSyncBus.publishTimer(
                TimerState(
                    running = running.copy(startEpochMs = longStartMs),
                    latest = sleepEntry,
                    todayCompletedMs = 3_600_000L,
                    recentEntries = listOf(sleepEntry, walkEntry),
                ),
            )
            shadowOf(Looper.getMainLooper()).idle()
            assertTrue(activity.findViewById<View>(R.id.btn_stopwatch_primary).performLongClick())
            shadowOf(Looper.getMainLooper()).idle()
            val stopMenu = ShadowPopupMenu.getLatestPopupMenu()
            assertNotNull(stopMenu)
            assertTrue(stopMenu!!.menu.findItem(0).isEnabled)
            assertTrue(stopMenu.menu.findItem(5).isEnabled)
            assertTrue(stopMenu.menu.findItem(10).isEnabled)
            assertFalse(stopMenu.menu.findItem(15).isEnabled)
            stopMenu.dismiss()
            shadowOf(Looper.getMainLooper()).idle()

            // Restore 65s running entry for subsequent assertions.
            LiveSyncBus.publishTimer(
                TimerState(
                    running = running,
                    latest = sleepEntry,
                    todayCompletedMs = 3_600_000L,
                    recentEntries = listOf(sleepEntry, walkEntry),
                ),
            )
            shadowOf(Looper.getMainLooper()).idle()

            // Tapping the stopwatch card opens the edit dialog with focus immediately on Title and Last end chip.
            activity.findViewById<View>(R.id.stopwatch_body).performClick()
            shadowOf(Looper.getMainLooper()).idle()
            val editDialog = ShadowDialog.getLatestDialog()
            assertNotNull(editDialog)
            val titleInput = editDialog!!.findViewById<EditText>(R.id.timer_title_input)
            val startInput = editDialog.findViewById<EditText>(R.id.timer_start_input)
            val timeChips = editDialog.findViewById<LinearLayout>(R.id.timer_time_chips)
            assertNotNull(titleInput)
            assertTrue(titleInput.isFocused)
            assertEquals("Deep work", titleInput.text.toString())
            assertEquals("Deep work".length, titleInput.selectionEnd)
            val expectedLastEndText = TimerTimeControl.formatTimeOfDay(sleepEndMs)
            val lastEndChip = (0 until timeChips.childCount)
                .map { timeChips.getChildAt(it) as TextView }
                .first { it.text.toString().contains(expectedLastEndText) }
            lastEndChip.performClick()
            shadowOf(Looper.getMainLooper()).idle()
            assertEquals(expectedLastEndText, startInput.text.toString())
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

            // Clicking OSL launches MainActivity as a standalone app instance in its own task.
            activity.findViewById<View>(R.id.btn_archive).performClick()
            val started = shadowOf(activity).nextStartedActivity
            assertEquals(MainActivity::class.java.name, started.component?.className)
            assertEquals(Intent.ACTION_MAIN, started.action)
            assertTrue(started.hasCategory(Intent.CATEGORY_LAUNCHER))
            assertTrue((started.flags and Intent.FLAG_ACTIVITY_NEW_TASK) != 0)
            assertTrue((started.flags and Intent.FLAG_ACTIVITY_RESET_TASK_IF_NEEDED) != 0)
            assertNull(started.getStringExtra(TimerNotificationService.EXTRA_OPEN_PATH))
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

        // MainActivity and launcher activities live in distinct tasks so OSL opens in standalone mode.
        val pkgInfo = pm.getPackageInfo(context.packageName, PackageManager.GET_ACTIVITIES)
        val activities = pkgInfo.activities.orEmpty().associateBy { it.name }
        val mainInfo = requireNotNull(activities[MainActivity::class.java.name])
        val launcherInfo = requireNotNull(activities[LauncherActivity::class.java.name])
        val searchInfo = requireNotNull(activities[AppSearchActivity::class.java.name])
        val settingsInfo = requireNotNull(activities[LauncherSettingsActivity::class.java.name])

        assertNotEquals(mainInfo.taskAffinity, launcherInfo.taskAffinity)
        assertEquals(launcherInfo.taskAffinity, searchInfo.taskAffinity)
        assertEquals(launcherInfo.taskAffinity, settingsInfo.taskAffinity)
        assertEquals(0, mainInfo.flags and ActivityInfo.FLAG_EXCLUDE_FROM_RECENTS)
        assertTrue((launcherInfo.flags and ActivityInfo.FLAG_EXCLUDE_FROM_RECENTS) != 0)
        assertTrue((searchInfo.flags and ActivityInfo.FLAG_EXCLUDE_FROM_RECENTS) != 0)
        assertTrue((settingsInfo.flags and ActivityInfo.FLAG_EXCLUDE_FROM_RECENTS) != 0)
    }

    @Test fun pendingMediaQueueUploadsToUniversalWikiEndpointAndRetriesOnFailure() {
        val dir = File(context.cacheDir, "test-media-queue-${System.nanoTime()}").apply { mkdirs() }
        try {
            val queue = PendingMediaQueue(dir)
            val tmp = File(dir, "capture.m4a.tmp").apply { writeBytes("audio-bytes".toByteArray()) }
            val queued = queue.enqueue(tmp, CaptureMode.AUDIO, Instant.parse("2026-12-27T11:30:45Z"))
            assertTrue(queued.name.matches(Regex("""\d{4}-\d{2}-\d{2}-\d{2}-\d{2}-\d{2}\.m4a""")))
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

            // Second attempt succeeds -> PUT /api/v1/wiki/file?path=Inbox/... and cleans up local queue.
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
            assertEquals("/api/v1/wiki/file?path=Inbox%2F${queued.name}", seenPath)
            assertEquals("Bearer tok", seenAuth)
            assertEquals("audio/mp4", seenType)
            assertEquals("audio-bytes", uploadedBytes.toString("UTF-8"))
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test fun recordingFilenamesFormatAudioVideoAndElapsedDuration() {
        val ts = Instant.parse("2026-12-27T09:05:03Z")
        assertEquals("2026-12-27-09-05-03.m4a", RecordingFilenames.create(CaptureMode.AUDIO, ts, ZoneOffset.UTC))
        assertEquals("2026-12-27-09-05-03.mp4", RecordingFilenames.create(CaptureMode.VIDEO, ts, ZoneOffset.UTC))
        assertEquals("2026-12-27-09-05-03.md", RecordingFilenames.create(CaptureMode.NOTE, ts, ZoneOffset.UTC))
        assertEquals("Hello\nworld\n", RecordingFilenames.formatNoteContent("  Hello\r\nworld  "))
        assertEquals("", RecordingFilenames.formatNoteContent("   "))
        assertEquals("audio/mp4", RecordingFilenames.contentTypeFor("2026-12-27-09-05-03.m4a"))
        assertEquals("video/mp4", RecordingFilenames.contentTypeFor("2026-12-27-09-05-03.mp4"))
        assertEquals("text/markdown; charset=utf-8", RecordingFilenames.contentTypeFor("2026-12-27-09-05-03.md"))
        assertEquals("Inbox/2026-12-27-09-05-03.m4a", RecordingFilenames.wikiPathFor("2026-12-27-09-05-03.m4a"))
        assertEquals("Inbox/2026-12-27-09-05-03.mp4", RecordingFilenames.wikiPathFor("2026-12-27-09-05-03.mp4"))
        assertEquals("Inbox/2026-12-27-09-05-03.md", RecordingFilenames.wikiPathFor("2026-12-27-09-05-03.md"))
        assertEquals("1:05", RecordingFilenames.formatDuration(65_400L))
    }

    @Test fun pendingMediaQueueUploadsTextNotesToWikiInboxAndDeduplicates() {
        val dir = File(context.cacheDir, "test-note-queue-${System.nanoTime()}").apply { mkdirs() }
        try {
            val queue = PendingMediaQueue(dir)
            val ts = Instant.parse("2026-12-28T19:20:00Z")
            val first = queue.enqueueNote(body = "First thought", now = ts, zone = ZoneOffset.UTC)
            val second = queue.enqueueNote(body = "Second thought", now = ts, zone = ZoneOffset.UTC)
            assertEquals("2026-12-28-19-20-00.md", first.name)
            assertEquals("2026-12-28-19-20-00-2.md", second.name)
            assertEquals(2, queue.pendingFiles().size)

            val seenPaths = mutableListOf<String>()
            val seenTypes = mutableListOf<String>()
            val seenBodies = mutableListOf<String>()
            val okClient = ServerClient("https://example.test", "tok") { url ->
                seenPaths += url.path + "?" + url.query
                val out = ByteArrayOutputStream()
                object : HttpURLConnection(url) {
                    override fun connect() {}
                    override fun disconnect() {}
                    override fun usingProxy() = false
                    override fun getResponseCode(): Int {
                        seenTypes += getRequestProperty("Content-Type").orEmpty()
                        seenBodies += out.toString("UTF-8")
                        return 200
                    }
                    override fun getOutputStream() = out
                    override fun getInputStream() = ByteArrayInputStream("""{"file":{"name":"ok.md"}}""".toByteArray())
                }
            }
            val result = queue.flush(okClient)
            assertEquals(2, result.uploaded)
            assertEquals(0, result.remaining)
            assertEquals(
                listOf(
                    "/api/v1/wiki/file?path=Inbox%2F2026-12-28-19-20-00-2.md",
                    "/api/v1/wiki/file?path=Inbox%2F2026-12-28-19-20-00.md",
                ),
                seenPaths,
            )
            assertEquals(
                listOf("text/markdown; charset=utf-8", "text/markdown; charset=utf-8"),
                seenTypes,
            )
            assertEquals(listOf("Second thought\n", "First thought\n"), seenBodies)
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test fun launcherInlineNoteModeFocusesInputQueuesNoteAndClearsCleanly() {
        val pendingDir = File(context.filesDir, "pending-recordings")
        pendingDir.deleteRecursively()
        val controller = Robolectric.buildActivity(LauncherActivity::class.java).setup()
        try {
            val activity = controller.get()
            shadowOf(Looper.getMainLooper()).idle()

            val recordBtn = activity.findViewById<View>(R.id.btn_record)
            val composer = activity.findViewById<MaterialCardView>(R.id.note_composer)
            val input = activity.findViewById<EditText>(R.id.note_input)
            val saveBtn = activity.findViewById<View>(R.id.btn_note_save)

            assertEquals(View.VISIBLE, recordBtn.visibility)
            assertEquals(View.GONE, composer.visibility)
            assertEquals(0, composer.strokeWidth)

            // Tapping Note switches inline to the single-box composer (no modal dialog) and focuses input.
            activity.findViewById<View>(R.id.btn_mode_note).performClick()
            shadowOf(Looper.getMainLooper()).idle()

            assertNull(ShadowDialog.getLatestDialog())
            assertEquals(View.GONE, recordBtn.visibility)
            assertEquals(View.VISIBLE, composer.visibility)
            assertTrue(input.isFocused)
            assertFalse(saveBtn.isEnabled)

            input.setText("Buy coffee beans")
            shadowOf(Looper.getMainLooper()).idle()
            assertTrue(saveBtn.isEnabled)

            saveBtn.performClick()
            shadowOf(Looper.getMainLooper()).idle()

            assertEquals("", input.text.toString())
            assertFalse(saveBtn.isEnabled)
            val queued = PendingMediaQueue(context).pendingFiles()
            assertEquals(1, queued.size)
            assertTrue(queued.single().name.matches(Regex("""\d{4}-\d{2}-\d{2}-\d{2}-\d{2}-\d{2}\.md""")))
            assertEquals("Buy coffee beans\n", queued.single().readText(Charsets.UTF_8))

            // Switching back to Audio restores hold-to-record cleanly.
            activity.findViewById<View>(R.id.btn_mode_audio).performClick()
            shadowOf(Looper.getMainLooper()).idle()
            assertEquals(View.VISIBLE, recordBtn.visibility)
            assertEquals(View.GONE, composer.visibility)
        } finally {
            controller.pause().stop().destroy()
            pendingDir.deleteRecursively()
        }
    }

    @Test fun pendingMoodQueueFlushesWillcoxSnapshotsWithAndWithoutNote() {
        val dir = File(context.cacheDir, "test-mood-queue-${System.nanoTime()}").apply { mkdirs() }
        try {
            val queue = PendingMoodQueue(dir)
            val ts1 = Instant.parse("2026-12-28T10:00:00Z")
            val ts2 = Instant.parse("2026-12-28T12:00:00Z")
            val relaxed = WillcoxWheelCatalog.summarize(listOf(WillcoxWheelCatalog.byId["relaxed"]!!))!!
            val combined = WillcoxWheelCatalog.summarize(
                listOf(WillcoxWheelCatalog.byId["confident"]!!, WillcoxWheelCatalog.byId["thankful"]!!),
            )!!
            queue.enqueue(summary = relaxed, note = "", now = ts1)
            queue.enqueue(summary = combined, note = "  Excited to ship  ", now = ts2)
            assertEquals(2, queue.pendingFiles().size)

            val sentOps = mutableListOf<org.json.JSONObject>()
            val okClient = ServerClient("https://example.test", "tok") { url ->
                val out = ByteArrayOutputStream()
                object : HttpURLConnection(url) {
                    override fun connect() {}
                    override fun disconnect() {}
                    override fun usingProxy() = false
                    override fun getResponseCode(): Int {
                        sentOps += org.json.JSONObject(out.toString("UTF-8"))
                        return 200
                    }
                    override fun getOutputStream() = out
                    override fun getInputStream() = ByteArrayInputStream("""{"status":"accepted"}""".toByteArray())
                }
            }
            val result = queue.flush(okClient, deviceId = "android-test")
            assertEquals(2, result.uploaded)
            assertEquals(0, result.remaining)
            assertEquals(2, sentOps.size)
            assertEquals("item.create", sentOps[0].getString("kind"))
            assertEquals("mood", sentOps[0].getJSONObject("payload").getString("stream_id"))
            val f0 = sentOps[0].getJSONObject("payload").getJSONObject("fields")
            assertEquals("relaxed", f0.getString("emotion"))
            assertEquals("peaceful", f0.getString("core"))
            assertEquals("content", f0.getString("secondary"))
            assertEquals(3, f0.getInt("ring"))
            assertEquals("Relaxed", f0.getString("title"))
            assertEquals("", sentOps[0].getJSONObject("payload").getString("body"))

            val f1 = sentOps[1].getJSONObject("payload").getJSONObject("fields")
            assertEquals("confident", f1.getString("emotion"))
            assertEquals("powerful", f1.getString("core"))
            assertEquals("Confident + Thankful", f1.getString("title"))
            assertEquals("Excited to ship", sentOps[1].getJSONObject("payload").getString("body"))
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test fun launcherMoodButtonNextToStopwatchOpensWillcoxWheelAndShowsLastMood() {
        val pendingMoodDir = File(context.filesDir, "pending-moods")
        pendingMoodDir.deleteRecursively()
        val controller = Robolectric.buildActivity(LauncherActivity::class.java).setup()
        try {
            val activity = controller.get()
            shadowOf(Looper.getMainLooper()).idle()

            val moodBtn = activity.findViewById<MaterialCardView>(R.id.btn_mood)
            val moodLabel = activity.findViewById<TextView>(R.id.mood_btn_label)
            assertEquals(View.VISIBLE, moodBtn.visibility)
            assertEquals(0, moodBtn.strokeWidth)
            assertEquals("Mood", moodLabel.text.toString())
            assertEquals(78, WillcoxWheelCatalog.all.size)

            moodBtn.performClick()
            shadowOf(Looper.getMainLooper()).idle()
            val dialog = ShadowDialog.getLatestDialog() as androidx.appcompat.app.AlertDialog
            assertNotNull(dialog)
            val wheel = dialog.findViewById<EmotionWheelView>(R.id.dialog_mood_wheel)!!
            val summary = dialog.findViewById<TextView>(R.id.dialog_mood_summary)!!
            val note = dialog.findViewById<EditText>(R.id.dialog_mood_note)!!
            val saveBtn = dialog.getButton(androidx.appcompat.app.AlertDialog.BUTTON_POSITIVE)
            assertFalse(saveBtn.isEnabled)

            // Same core family replaces in place; distinct core families allow mixed emotions.
            wheel.toggleEmotionById("relaxed")
            wheel.toggleEmotionById("serene")
            wheel.toggleEmotionById("hopeful")
            shadowOf(Looper.getMainLooper()).idle()
            assertTrue(saveBtn.isEnabled)
            assertEquals("Serene + Hopeful", summary.text.toString())

            note.setText("Grateful evening")
            saveBtn.performClick()
            shadowOf(Looper.getMainLooper()).idle()

            assertEquals("Serene + Hopeful", moodLabel.text.toString())
            val queued = PendingMoodQueue(context).pendingFiles()
            assertEquals(1, queued.size)
            val savedJson = org.json.JSONObject(queued.single().readText(Charsets.UTF_8))
            assertEquals("serene", savedJson.getString("emotion"))
            assertEquals("peaceful", savedJson.getString("core"))
            assertEquals("loving", savedJson.getString("secondary"))
            assertEquals("Serene + Hopeful", savedJson.getString("title"))
            assertEquals("Grateful evening", savedJson.getString("body"))
        } finally {
            controller.pause().stop().destroy()
            pendingMoodDir.deleteRecursively()
        }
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
            val previewCard = activity.findViewById<View>(R.id.record_preview_card)
            assertEquals(LinearLayout.HORIZONTAL, body.orientation)
            assertEquals(activity.dpToPx(1040), body.layoutParams.width)
            assertSame(cardsPane, activity.findViewById<View>(R.id.hypothesis_strip).parent)
            assertEquals(activity.dpToPx(96), previewCard.layoutParams.width)
            assertEquals(activity.dpToPx(54), previewCard.layoutParams.height)
        } finally {
            controller.pause().stop().destroy()
        }
    }

    @Test fun cameraOrientationComputesVideoHintAcrossRotationsAndHysteresis() {
        val front = CameraCharacteristics.LENS_FACING_FRONT
        val back = CameraCharacteristics.LENS_FACING_BACK

        // Portrait-natural phone: front sensor = 270, back sensor = 90.
        assertEquals(270, CameraOrientation.computeVideoOrientationHint(270, CameraOrientation.surfaceRotationToDegrees(Surface.ROTATION_0), front))
        assertEquals(0, CameraOrientation.computeVideoOrientationHint(270, CameraOrientation.surfaceRotationToDegrees(Surface.ROTATION_90), front))
        assertEquals(90, CameraOrientation.computeVideoOrientationHint(270, CameraOrientation.surfaceRotationToDegrees(Surface.ROTATION_180), front))
        assertEquals(180, CameraOrientation.computeVideoOrientationHint(270, CameraOrientation.surfaceRotationToDegrees(Surface.ROTATION_270), front))

        assertEquals(90, CameraOrientation.computeVideoOrientationHint(90, CameraOrientation.surfaceRotationToDegrees(Surface.ROTATION_0), back))
        assertEquals(0, CameraOrientation.computeVideoOrientationHint(90, CameraOrientation.surfaceRotationToDegrees(Surface.ROTATION_90), back))
        assertEquals(270, CameraOrientation.computeVideoOrientationHint(90, CameraOrientation.surfaceRotationToDegrees(Surface.ROTATION_180), back))
        assertEquals(180, CameraOrientation.computeVideoOrientationHint(90, CameraOrientation.surfaceRotationToDegrees(Surface.ROTATION_270), back))

        // Landscape-natural tablet: sensor = 0.
        assertEquals(0, CameraOrientation.computeVideoOrientationHint(0, 0, front))
        assertEquals(90, CameraOrientation.computeVideoOrientationHint(0, 90, front))
        assertEquals(270, CameraOrientation.computeVideoOrientationHint(0, 90, back))

        // OrientationEventListener clockwise degrees -> CCW display degrees & hysteresis.
        assertEquals(0, CameraOrientation.deviceClockwiseToDisplayDegrees(0))
        assertEquals(90, CameraOrientation.deviceClockwiseToDisplayDegrees(270))
        assertEquals(180, CameraOrientation.deviceClockwiseToDisplayDegrees(180))
        assertEquals(270, CameraOrientation.deviceClockwiseToDisplayDegrees(90))

        assertEquals(0, CameraOrientation.snapClockwiseDegrees(12, OrientationEventListener.ORIENTATION_UNKNOWN))
        assertEquals(0, CameraOrientation.snapClockwiseDegrees(50, 0)) // within hysteresis band
        assertEquals(90, CameraOrientation.snapClockwiseDegrees(60, 0)) // past hysteresis threshold
        assertEquals(90, CameraOrientation.snapClockwiseDegrees(OrientationEventListener.ORIENTATION_UNKNOWN, 90))
    }

    @Test fun cameraPreviewTransformRotatesAndCenterCropsWithoutDistortion() {
        // Portrait 9:16 view with 16:9 rotated sensor buffer -> exact 1:1 fit.
        val portrait = CameraOrientation.computePreviewTransform(54, 96, 1280, 720, 270, Surface.ROTATION_0)
        val portraitRect = RectF(0f, 0f, 54f, 96f)
        portrait.mapRect(portraitRect)
        assertEquals(0f, portraitRect.left, 0.05f)
        assertEquals(0f, portraitRect.top, 0.05f)
        assertEquals(54f, portraitRect.right, 0.05f)
        assertEquals(96f, portraitRect.bottom, 0.05f)

        // Landscape left (ROTATION_90): buffer right-mid (user's head) maps to top-center of 96x54 view.
        val landLeft = CameraOrientation.computePreviewTransform(96, 54, 1280, 720, 270, Surface.ROTATION_90)
        val headLeft = floatArrayOf(96f, 27f)
        landLeft.mapPoints(headLeft)
        assertEquals(48f, headLeft[0], 0.05f)
        assertEquals(0f, headLeft[1], 0.05f)

        // Landscape right (ROTATION_270): buffer left-mid (user's head) maps to top-center of 96x54 view.
        val landRight = CameraOrientation.computePreviewTransform(96, 54, 1280, 720, 270, Surface.ROTATION_270)
        val headRight = floatArrayOf(0f, 27f)
        landRight.mapPoints(headRight)
        assertEquals(48f, headRight[0], 0.05f)
        assertEquals(0f, headRight[1], 0.05f)

        // Reverse portrait (ROTATION_180): buffer bottom-mid maps to top-center.
        val upsideDown = CameraOrientation.computePreviewTransform(54, 96, 1280, 720, 270, Surface.ROTATION_180)
        val headDown = floatArrayOf(27f, 96f)
        upsideDown.mapPoints(headDown)
        assertEquals(27f, headDown[0], 0.05f)
        assertEquals(0f, headDown[1], 0.05f)

        // 4:3 buffer in 9:16 portrait view preserves 3:4 aspect ratio by center-cropping horizontally.
        val fourByThree = CameraOrientation.computePreviewTransform(54, 96, 960, 720, 90, Surface.ROTATION_0)
        val croppedRect = RectF(0f, 0f, 54f, 96f)
        fourByThree.mapRect(croppedRect)
        assertEquals(72f, croppedRect.width(), 0.05f)
        assertEquals(96f, croppedRect.height(), 0.05f)
        assertEquals(27f, croppedRect.centerX(), 0.05f)
    }
}
