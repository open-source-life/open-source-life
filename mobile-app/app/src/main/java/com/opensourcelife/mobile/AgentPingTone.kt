package com.opensourcelife.mobile

import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.exp
import kotlin.math.min
import kotlin.math.pow
import kotlin.math.roundToInt
import kotlin.math.sin

/**
 * Synthesizes a clean, warm, very simple 3-note harmonic chime ringtone (F5 → A5 → C6)
 * with smooth click-free envelopes and a continuous volume crescendo strictly from 0.
 */
object AgentPingTone {
    const val SAMPLE_RATE = 44_100
    const val LOOP_DURATION_MS = 2_400L
    private const val LOOP_SAMPLES = ((SAMPLE_RATE * LOOP_DURATION_MS) / 1_000L).toInt()
    private const val DEFAULT_RAMP_MS = 10_000L

    private data class ChimeNote(
        val startSec: Double,
        val durationSec: Double,
        val freqHz: Double,
        val amp: Double,
        val decayRate: Double,
    )

    // Simple, bright, calm F-major triad chime (698 Hz → 880 Hz → 1046 Hz) that sounds
    // warm up close and remains unmistakable across a room on phone speakers.
    private val MOTIF = listOf(
        ChimeNote(startSec = 0.00, durationSec = 0.75, freqHz = 698.46, amp = 0.62, decayRate = 4.2),
        ChimeNote(startSec = 0.26, durationSec = 0.75, freqHz = 880.00, amp = 0.68, decayRate = 4.0),
        ChimeNote(startSec = 0.52, durationSec = 1.18, freqHz = 1046.50, amp = 0.78, decayRate = 2.9),
    )

    /** Cached normalized mono PCM loop in [-1.0, 1.0]. */
    private val loopUnitSamples: FloatArray by lazy { renderLoopUnitSamples() }

    /** Computes the crescendo duration (ms) for a given total ring duration. */
    fun rampDurationMs(totalDurationMs: Long): Long {
        if (totalDurationMs <= 0L) return 0L
        return min(DEFAULT_RAMP_MS, maxOf(3_000L, totalDurationMs / 2L))
    }

    /**
     * Smooth perceptual volume ramp starting strictly at 0.0 at t=0 and reaching 1.0 at rampDurationMs.
     * Uses a quadratic ease-in curve so loudness grows naturally without startling bursts.
     */
    fun rampGain(elapsedMs: Long, rampDurationMs: Long): Float {
        if (elapsedMs <= 0L) return 0f
        if (rampDurationMs <= 0L) return 1f
        val p = (elapsedMs.toDouble() / rampDurationMs.toDouble()).coerceIn(0.0, 1.0)
        return p.pow(1.5).toFloat()
    }

    /**
     * Fills [out] with 16-bit PCM samples starting at [startSampleIndex], applying a sample-accurate
     * volume ramp from 0.0 up to [peakGain].
     */
    fun fillPcmChunk(
        out: ShortArray,
        startSampleIndex: Long,
        rampDurationMs: Long,
        peakGain: Float = 1.0f,
    ) {
        val base = loopUnitSamples
        val loopLen = base.size
        val rampSamples = (rampDurationMs * SAMPLE_RATE) / 1_000.0
        val clampedPeak = peakGain.coerceIn(0f, 1f)

        for (i in out.indices) {
            val sampleIdx = startSampleIndex + i
            val gain = if (sampleIdx <= 0L) {
                0.0
            } else if (rampSamples <= 0.0 || sampleIdx >= rampSamples) {
                clampedPeak.toDouble()
            } else {
                val p = sampleIdx / rampSamples
                p.pow(1.5) * clampedPeak
            }
            val loopIdx = ((sampleIdx % loopLen) + loopLen).toInt() % loopLen
            val scaled = (base[loopIdx] * gain * Short.MAX_VALUE).roundToInt()
                .coerceIn(Short.MIN_VALUE.toInt(), Short.MAX_VALUE.toInt())
            out[i] = scaled.toShort()
        }
    }

    internal fun renderLoopUnitSamples(): FloatArray {
        val mix = DoubleArray(LOOP_SAMPLES)
        val attackSec = 0.018
        val releaseSec = 0.045

        for (note in MOTIF) {
            val startIdx = (note.startSec * SAMPLE_RATE).roundToInt().coerceIn(0, LOOP_SAMPLES)
            val lenSamples = (note.durationSec * SAMPLE_RATE).roundToInt()
            val endIdx = min(LOOP_SAMPLES, startIdx + lenSamples)
            val omega = 2.0 * PI * note.freqHz

            for (i in startIdx until endIdx) {
                val t = (i - startIdx).toDouble() / SAMPLE_RATE
                val remaining = note.durationSec - t

                val attackEnv = if (t < attackSec) {
                    0.5 * (1.0 - cos(PI * t / attackSec))
                } else {
                    1.0
                }
                val releaseEnv = if (remaining < releaseSec) {
                    0.5 * (1.0 - cos(PI * (remaining.coerceAtLeast(0.0)) / releaseSec))
                } else {
                    1.0
                }
                val decayEnv = exp(-t * note.decayRate)
                val envelope = attackEnv * releaseEnv * decayEnv

                val fundamental = sin(omega * t)
                val harmonic2 = 0.16 * sin(2.0 * omega * t) * exp(-t * 5.5)
                val harmonic3 = 0.04 * sin(3.0 * omega * t) * exp(-t * 9.0)

                mix[i] += note.amp * envelope * (fundamental + harmonic2 + harmonic3)
            }
        }

        var maxAbs = 0.0
        for (v in mix) {
            val a = abs(v)
            if (a > maxAbs) maxAbs = a
        }
        val norm = if (maxAbs > 0.0) 0.90 / maxAbs else 1.0
        return FloatArray(LOOP_SAMPLES) { idx -> (mix[idx] * norm).toFloat() }
    }
}
