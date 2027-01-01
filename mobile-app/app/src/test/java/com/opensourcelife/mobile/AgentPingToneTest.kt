package com.opensourcelife.mobile

import org.junit.Assert.*
import org.junit.Test
import kotlin.math.abs

class AgentPingToneTest {
    @Test fun rampIsSilentForFirstThreeSecondsThenGrowsVerySlowly() {
        val rampMs = AgentPingTone.DEFAULT_RAMP_MS
        assertEquals(0f, AgentPingTone.rampGain(-100L, rampMs), 0.0001f)
        assertEquals(0f, AgentPingTone.rampGain(0L, rampMs), 0.0001f)
        assertEquals(0f, AgentPingTone.rampGain(1_500L, rampMs), 0.0001f)
        assertEquals(0f, AgentPingTone.rampGain(3_000L, rampMs), 0.0001f)

        // Immediately after 3s, sound is barely audible (whisper-quiet).
        val at4s = AgentPingTone.rampGain(4_000L, rampMs)
        assertTrue("expected very little sound at 4s, got $at4s", at4s > 0.001f && at4s < 0.01f)

        // Still very gentle at 15s and 30s.
        val at15s = AgentPingTone.rampGain(15_000L, rampMs)
        val at30s = AgentPingTone.rampGain(30_000L, rampMs)
        assertTrue("expected quiet gain at 15s, got $at15s", at15s > at4s && at15s < 0.02f)
        assertTrue("expected soft gain at 30s, got $at30s", at30s > at15s && at30s < 0.04f)

        var prev = 0f
        for (ms in listOf(3_500L, 4_000L, 10_000L, 30_000L, 60_000L, 90_000L, 103_000L)) {
            val g = AgentPingTone.rampGain(ms, rampMs)
            assertTrue("expected gain($ms)=$g > $prev", g > prev)
            prev = g
        }
        assertEquals(1f, AgentPingTone.rampGain(103_000L, rampMs), 0.0001f)
        assertEquals(1f, AgentPingTone.rampGain(150_000L, rampMs), 0.0001f)
    }

    @Test fun pcmChunkIsSilentForThreeSecondsThenStartsQuietAndReachesFullWithoutClipping() {
        val sampleRate = AgentPingTone.SAMPLE_RATE
        val rampMs = AgentPingTone.DEFAULT_RAMP_MS

        // Entire first 3 seconds must be exact zero.
        val silentChunk = ShortArray(sampleRate * 3)
        AgentPingTone.fillPcmChunk(silentChunk, startSampleIndex = 0L, rampDurationMs = rampMs)
        assertEquals(0, silentChunk.maxOf { abs(it.toInt()) })

        // Right after 3s (3s..4s), peak amplitude is very small (>0, << full volume).
        val softChunk = ShortArray(sampleRate)
        AgentPingTone.fillPcmChunk(softChunk, startSampleIndex = sampleRate * 3L, rampDurationMs = rampMs)
        val softPeak = softChunk.maxOf { abs(it.toInt()) }
        assertTrue("expected very gentle audible signal at 3-4s, got $softPeak", softPeak in 20..400)

        // At full volume (after 103s, aligned to a chime motif start), peak is loud without clipping.
        val loopSamples = (sampleRate * AgentPingTone.LOOP_DURATION_MS) / 1_000L
        val fullStart = sampleRate * 3L + loopSamples * 45L // 3s + 108s = 111s
        val fullChunk = ShortArray(sampleRate)
        AgentPingTone.fillPcmChunk(fullChunk, startSampleIndex = fullStart, rampDurationMs = rampMs)
        val fullPeak = fullChunk.maxOf { abs(it.toInt()) }

        assertTrue("expected soft peak ($softPeak) << full peak ($fullPeak)", softPeak * 50 < fullPeak)
        assertTrue("expected full peak ($fullPeak) to be clearly loud", fullPeak > 20_000)
        assertTrue("expected no hard clipping", fullPeak <= Short.MAX_VALUE)
    }

    @Test fun rampDurationStaysConsistentlySlow() {
        assertEquals(100_000L, AgentPingTone.rampDurationMs(120_000L))
        assertEquals(100_000L, AgentPingTone.rampDurationMs(60_000L))
        assertEquals(100_000L, AgentPingTone.rampDurationMs(15_000L))
        assertEquals(0L, AgentPingTone.rampDurationMs(0L))
    }
}
