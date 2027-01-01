package com.opensourcelife.mobile

import android.content.Context
import android.view.View
import android.widget.Chronometer
import android.widget.FrameLayout
import android.widget.TextView
import androidx.test.core.app.ApplicationProvider
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.time.Instant

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class WidgetsTest {
    private class StubConnection(
        url: URL,
        private val status: Int = 200,
        private val response: ByteArray = "{}".toByteArray(),
    ) : HttpURLConnection(url) {
        val body = ByteArrayOutputStream()
        override fun connect() {}
        override fun disconnect() {}
        override fun usingProxy() = false
        override fun getResponseCode() = status
        override fun getInputStream() = ByteArrayInputStream(response)
        override fun getOutputStream() = body
    }

    private fun sampleJournalJson(): JSONObject = JSONObject(
        """
        {
          "days": ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"],
          "timeZone": "Europe/Moscow",
          "measures": {
            "study": { "name": "Net study time", "unit": "s", "summary": "sum" },
            "interruptions": { "name": "Task switches", "unit": "", "summary": "sum" }
          },
          "weeks": {
            "2026-w51": {
              "title": "Deferred Optimization",
              "hypothesis": "Write ideas down and review in the evening.",
              "metrics": [
                {
                  "key": "study",
                  "dailyTarget": [21600, 21600, 21600, 21600, 21600, 21600, 0],
                  "values": [21827, 18000, null, null, null, null, null]
                },
                {
                  "key": "interruptions",
                  "values": [0, 1, null, null, null, null, null]
                }
              ]
            }
          }
        }
        """.trimIndent(),
    )

    @Test fun parsesActiveWeekHypothesisAndDailyStates() {
        val now = Instant.parse("2026-12-16T10:00:00Z") // Wed of 2026-w51
        val state = HypothesisSyncClient.parseJournalData(
            data = sampleJournalJson(),
            statusByWeek = mapOf("2026-w51" to "Testing"),
            now = now,
        )
        assertNotNull(state)
        state!!
        assertEquals("This week’s hypothesis", state.label)
        assertEquals("2026-w51", state.weekId)
        assertEquals("Dec 14–20", state.dateRange)
        assertEquals("Deferred Optimization", state.title)
        assertEquals("Testing", state.status)
        assertEquals(2, state.todayIndex) // Wednesday

        val primary = state.primaryMetric
        assertNotNull(primary)
        primary!!
        assertEquals("Net study time", primary.name)
        assertEquals(1, primary.daysMet)
        assertEquals(6, primary.goalDays)
        assertEquals("6h", primary.formattedGoal)
        assertEquals("11h 3m", primary.formattedValue)
        assertEquals(
            listOf(
                DayStatus.MET,
                DayStatus.MISSED,
                DayStatus.UNRECORDED,
                DayStatus.UNRECORDED,
                DayStatus.UNRECORDED,
                DayStatus.UNRECORDED,
                DayStatus.REST,
            ),
            primary.dayStates,
        )

        val secondary = state.secondaryMetric
        assertNotNull(secondary)
        assertEquals("Task switches", secondary!!.name)
        assertEquals("1", secondary.formattedValue)
    }

    @Test fun sseWatcherDistinguishesStopwatchAndHypothesisEvents() {
        val sse = """
            id: 1
            event: invalidate
            data: {"stream_id":"time_entries","kind":"item.create"}

            id: 2
            event: invalidate
            data: {"stream_id":"hypotheses","kind":"item.update"}

            id: 3
            event: invalidate
            data: {"kind":"preferences.update","item_id":"journal"}

            id: 4
            event: invalidate
            data: {"stream_id":"notes","kind":"item.create"}

        """.trimIndent().toByteArray()

        val events = mutableListOf<WatchEventKind>()
        val client = TimerSyncClient("https://example.test", "tok") { url ->
            StubConnection(url, 200, sse)
        }
        client.watchWidgetEvents(shouldContinue = { true }) { events.add(it) }
        assertEquals(
            listOf(WatchEventKind.TIME_ENTRIES, WatchEventKind.HYPOTHESES, WatchEventKind.HYPOTHESES),
            events,
        )
    }

    @Test fun widgetStateStorePersistsTimerAndHypothesis() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val store = WidgetStateStore(context)

        val entry = TimerEntry("t1", "r1", "Study", "Math", "#0056d2", 1_700_000_000_000L, null)
        val timerState = TimerState(running = entry, latest = null, todayCompletedMs = 3_600_000L)
        store.saveTimer(timerState)
        assertEquals(timerState, store.loadTimer())

        val hyp = HypothesisSyncClient.parseJournalData(
            sampleJournalJson(),
            mapOf("2026-w51" to "Testing"),
            Instant.parse("2026-12-16T10:00:00Z"),
        )!!
        store.saveHypothesis(hyp)
        val loadedHyp = store.loadHypothesis()
        assertNotNull(loadedHyp)
        assertEquals(hyp.weekId, loadedHyp!!.weekId)
        assertEquals(hyp.title, loadedHyp.title)
        assertEquals(hyp.primaryMetric?.dayStates, loadedHyp.primaryMetric?.dayStates)
    }

    @Test fun stopwatchWidgetRendersRunningIdleAndUnpairedStates() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val nowMs = Instant.parse("2026-12-27T08:00:00Z").toEpochMilli()
        val running = TimerEntry("t1", "r1", "Deep work", "OSL", "#0056d2", nowMs - 600_000L, null)

        val runningViews = StopwatchWidgetProvider.buildRemoteViews(
            context = context,
            state = TimerState(running = running, todayCompletedMs = 3_600_000L),
            paired = true,
            nowMs = nowMs,
            elapsedRealtimeMs = 10_000_000L,
        )
        val runningRoot = runningViews.apply(context, FrameLayout(context))
        assertEquals(View.VISIBLE, runningRoot.findViewById<View>(R.id.widget_timer_dot).visibility)
        assertEquals(View.VISIBLE, runningRoot.findViewById<Chronometer>(R.id.widget_timer_chronometer).visibility)
        assertEquals(View.GONE, runningRoot.findViewById<View>(R.id.widget_timer_idle_clock).visibility)
        assertEquals(View.VISIBLE, runningRoot.findViewById<View>(R.id.widget_btn_stop).visibility)
        assertEquals(View.GONE, runningRoot.findViewById<View>(R.id.widget_btn_start).visibility)
        assertEquals(View.VISIBLE, runningRoot.findViewById<View>(R.id.widget_timer_label).visibility)
        assertEquals("Deep work · OSL", runningRoot.findViewById<TextView>(R.id.widget_timer_label).text.toString())

        val untitledRunning = TimerEntry("t2", "r2", "", "", "", nowMs - 60_000L, null)
        val untitledViews = StopwatchWidgetProvider.buildRemoteViews(
            context = context,
            state = TimerState(running = untitledRunning, todayCompletedMs = 0L),
            paired = true,
            nowMs = nowMs,
            elapsedRealtimeMs = 10_000_000L,
        )
        val untitledRoot = untitledViews.apply(context, FrameLayout(context))
        assertEquals("Tap to name…", untitledRoot.findViewById<TextView>(R.id.widget_timer_label).text.toString())

        val latest = TimerEntry("t0", "r0", "Reading", "Books", "#0056d2", nowMs - 7_200_000L, nowMs - 3_600_000L)
        val recent2 = TimerEntry("t-1", "r-1", "Sleep", "Health", "#036c4a", nowMs - 20_000_000L, nowMs - 8_000_000L)
        val idleViews = StopwatchWidgetProvider.buildRemoteViews(
            context = context,
            state = TimerState(running = null, latest = latest, todayCompletedMs = 3_600_000L, recentEntries = listOf(latest, recent2)),
            paired = true,
            nowMs = nowMs,
            elapsedRealtimeMs = 10_000_000L,
        )
        val idleRoot = idleViews.apply(context, FrameLayout(context))
        assertEquals(View.GONE, idleRoot.findViewById<View>(R.id.widget_timer_dot).visibility)
        assertEquals(View.GONE, idleRoot.findViewById<View>(R.id.widget_timer_chronometer).visibility)
        assertEquals(View.GONE, idleRoot.findViewById<View>(R.id.widget_timer_label).visibility)
        assertEquals(View.VISIBLE, idleRoot.findViewById<View>(R.id.widget_btn_start).visibility)
        assertEquals(View.VISIBLE, idleRoot.findViewById<View>(R.id.widget_recents_row).visibility)
        assertEquals("Reading", idleRoot.findViewById<TextView>(R.id.widget_recent_0).text.toString())
        assertEquals("Sleep", idleRoot.findViewById<TextView>(R.id.widget_recent_1).text.toString())
        assertEquals(View.GONE, idleRoot.findViewById<View>(R.id.widget_recent_2).visibility)
        assertEquals(View.GONE, idleRoot.findViewById<View>(R.id.widget_btn_stop).visibility)

        val unpairedViews = StopwatchWidgetProvider.buildRemoteViews(
            context = context,
            state = TimerState(),
            paired = false,
            nowMs = nowMs,
            elapsedRealtimeMs = 10_000_000L,
        )
        val unpairedRoot = unpairedViews.apply(context, FrameLayout(context))
        assertEquals(View.VISIBLE, unpairedRoot.findViewById<View>(R.id.widget_btn_connect).visibility)
        assertEquals(View.GONE, unpairedRoot.findViewById<View>(R.id.widget_btn_start).visibility)
    }

    @Test fun hypothesisWidgetRendersWeekStatusAndMetricCard() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val state = HypothesisSyncClient.parseJournalData(
            sampleJournalJson(),
            mapOf("2026-w51" to "Testing"),
            Instant.parse("2026-12-16T10:00:00Z"),
        )!!

        val views = HypothesisWidgetProvider.buildRemoteViews(context, state)
        val root = views.apply(context, FrameLayout(context))
        assertEquals("This week’s hypothesis", root.findViewById<TextView>(R.id.widget_hyp_label).text.toString())
        assertEquals("2026-w51", root.findViewById<TextView>(R.id.widget_hyp_week_id).text.toString())
        assertEquals("Testing", root.findViewById<TextView>(R.id.widget_hyp_status).text.toString())
        assertEquals("Deferred Optimization", root.findViewById<TextView>(R.id.widget_hyp_title).text.toString())
        assertEquals("1/6 days", root.findViewById<TextView>(R.id.widget_hyp_metric_hero).text.toString())
        assertEquals(View.VISIBLE, root.findViewById<View>(R.id.widget_hyp_days_row).visibility)
        assertEquals("Mo", root.findViewById<TextView>(R.id.widget_day_label_0).text.toString())
        assertEquals("Su", root.findViewById<TextView>(R.id.widget_day_label_6).text.toString())
    }
}
