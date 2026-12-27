package com.opensourcelife.mobile

import org.junit.Assert.*
import org.junit.Test

class UsageTodayTest {
    @Test fun clipsAtMidnightAndIncludesCurrentSession() {
        val usage = UsageWindow(1000, 5000)
        usage.resume("a", "main", 500)
        usage.pause("a", "main", 2000)
        usage.resume("b", "main", 3000)
        assertEquals(mapOf("a" to 1000L, "b" to 2000L), usage.result())
    }

    @Test fun activitiesInSamePackageDoNotDoubleCount() {
        val usage = UsageWindow(0, 5000)
        usage.resume("a", "first", 1000)
        usage.resume("a", "second", 2000)
        usage.pause("a", "first", 2500)
        usage.pause("a", "second", 4000)
        assertEquals(3000L, usage.result()["a"])
    }

    @Test fun screenOffEndsAllForegroundTime() {
        val usage = UsageWindow(0, 5000)
        usage.resume("a", "main", 1000)
        usage.stop(2000)
        usage.pause("a", "main", 3000)
        assertEquals(1000L, usage.result()["a"])
    }

    @Test fun previousDayAndUnmatchedPausesDoNotAddTime() {
        val usage = UsageWindow(3000, 5000)
        usage.pause("b", "main", 3500)
        usage.resume("a", "main", 1000)
        usage.pause("a", "main", 2000)
        assertEquals(mapOf("a" to 0L), usage.result())
    }

    @Test fun formatsCompactUsageDurations() {
        assertEquals("0m", UsageToday.formatDuration(0L))
        assertEquals("<1m", UsageToday.formatDuration(59_000L))
        assertEquals("2m", UsageToday.formatDuration(120_000L))
        assertEquals("1h 2m", UsageToday.formatDuration(3_720_000L))
    }
}
