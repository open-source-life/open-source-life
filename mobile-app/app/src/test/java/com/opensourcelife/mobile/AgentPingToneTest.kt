package com.opensourcelife.mobile

import org.junit.Assert.*
import org.junit.Test
import kotlin.math.abs

class AgentPingToneTest {
    @Test fun rampStartsStrictlyAtZeroAndIncreasesMonotonicallyToFull() {
        assertEquals(0f, AgentPingTone.rampGain(0L, 12_000L), 0.0001f)
        assertEquals(0f, AgentPingTone.rampGain(-100L, 12_000L), 0.0001f)

        var prev = 0f
        for (ms in listOf(500L, 2_000L, 6_000L, 10_000L, 12_000L)) {
            val g = AgentPingTone.rampGain(ms, 12_000L)
            assertTrue("expected gain($ms)=$g > $prev", g > prev)
            prev = g
        }
        assertEquals(1f, AgentPingTone.rampGain(12_000L, 12_000L), 0.0001f)
        assertEquals(1f, AgentPingTone.rampGain(30_000L, 12_000L), 0.0001f)
    }

    @Test fun pcmChunkStartsSilentAndGrowsLoudWithoutClipping() {
        val sampleRate = AgentPingTone.SAMPLE_RATE
        val rampMs = 10_000L

        // Sample 0 must be exact 0 (silent start).
        val firstChunk = ShortArray(sampleRate / 10)
        AgentPingTone.fillPcmChunk(firstChunk, startSampleIndex = 0L, rampDurationMs = rampMs)
        assertEquals(0.toShort(), firstChunk[0])

        // Peak amplitude in the first 0.5s must be much quieter than at full volume (12s into ring).
        val earlyChunk = ShortArray(sampleRate)
        AgentPingTone.fillPcmChunk(earlyChunk, startSampleIndex = 0L, rampDurationMs = rampMs)
        val earlyPeak = earlyChunk.maxOf { abs(it.toInt()) }

        val fullChunk = ShortArray(sampleRate)
        val loopSamples = (sampleRate * AgentPingTone.LOOP_DURATION_MS) / 1_000L
        AgentPingTone.fillPcmChunk(fullChunk, startSampleIndex = loopSamples * 5L, rampDurationMs = rampMs)
        val fullPeak = fullChunk.maxOf { abs(it.toInt()) }

        assertTrue("expected early peak ($earlyPeak) << full peak ($fullPeak)", earlyPeak * 10 < fullPeak)
        assertTrue("expected full peak ($fullPeak) to be clearly loud", fullPeak > 20_000)
        assertTrue("expected no hard clipping", fullPeak <= Short.MAX_VALUE)
    }

    @Test fun rampDurationAdaptsForShortAndLongPings() {
        assertEquals(10_000L, AgentPingTone.rampDurationMs(60_000L))
        assertEquals(5_000L, AgentPingTone.rampDurationMs(10_000L))
        assertEquals(3_000L, AgentPingTone.rampDurationMs(4_000L))
    }
}
