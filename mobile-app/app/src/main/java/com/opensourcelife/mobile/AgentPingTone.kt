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
 * Synthesizes a clean, warm, simple 3-note harmonic chime ringtone (F5 → A5 → C6)
 * with click-free envelopes, a 3-second silent lead-in, and an ultra-slow perceptual
 * crescendo (10x slower than before) from whisper-quiet up to full alarm volume.
 */
object AgentPingTone {
    const val SAMPLE_RATE = 44_100
    const val LOOP_DURATION_MS = 2_400L
    const val SILENT_LEAD_IN_MS = 3_000L
    const val DEFAULT_RAMP_MS = 100_000L
    private const val ONSET_FADE_MS = 1_000.0
    private const val MIN_DB = -48.0
    private const val LOOP_SAMPLES = ((SAMPLE_RATE * LOOP_DURATION_MS) / 1_000L).toInt()

    private data class ChimeNote(
        val startSec: Double,
        val durationSec: Double,
        val freqHz: Double,
        val amp: Double,
        val decayRate: Double,
    )

    // Simple, bright, calm F-major triad chime (698 Hz → 880 Hz → 1046 Hz) that sounds
    // gentle up close and remains clear across a room at higher volume.
    private val MOTIF = listOf(
        ChimeNote(startSec = 0.00, durationSec = 0.75, freqHz = 698.46, amp = 0.62, decayRate = 4.2),
        ChimeNote(startSec = 0.26, durationSec = 0.75, freqHz = 880.00, amp = 0.68, decayRate = 4.0),
        ChimeNote(startSec = 0.52, durationSec = 1.18, freqHz = 1046.50, amp = 0.78, decayRate = 2.9),
    )

    /** Cached normalized mono PCM loop in [-1.0, 1.0]. */
    private val loopUnitSamples: FloatArray by lazy { renderLoopUnitSamples() }

    /**
     * Returns the consistent slow crescendo duration (ms) applied after [SILENT_LEAD_IN_MS].
     * Kept independent of short ping durations so volume never rushes up suddenly.
     */
    fun rampDurationMs(totalDurationMs: Long): Long {
        if (totalDurationMs <= 0L) return 0L
        return DEFAULT_RAMP_MS
    }

    /**
     * Perceptual volume envelope:
     * - 0.0 for the first [SILENT_LEAD_IN_MS] (3 seconds of complete silence)
     * - Smoothly fades in at 3s to a whisper-quiet -48 dB floor
     * - Grows at a steady perceptual dB/sec rate over [rampDurationMs] (default 100s) up to 1.0
     */
    fun rampGain(elapsedMs: Long, rampDurationMs: Long): Float =
        rampGainDouble(elapsedMs.toDouble(), rampDurationMs.toDouble()).toFloat()

    private fun rampGainDouble(elapsedMs: Double, rampDurationMs: Double): Double {
        if (elapsedMs <= SILENT_LEAD_IN_MS.toDouble()) return 0.0
        val activeMs = elapsedMs - SILENT_LEAD_IN_MS.toDouble()
        if (rampDurationMs <= 0.0) return 1.0
        val p = (activeMs / rampDurationMs).coerceIn(0.0, 1.0)
        val fade = (activeMs / ONSET_FADE_MS).coerceIn(0.0, 1.0)
        val db = MIN_DB * (1.0 - p)
        return (fade * 10.0.pow(db / 20.0)).coerceIn(0.0, 1.0)
    }

    /**
     * Fills [out] with 16-bit PCM samples starting at [startSampleIndex].
     * Emits pure silence during [SILENT_LEAD_IN_MS], then starts the chime motif cleanly
     * at sample 0 of the loop while applying the sample-accurate slow perceptual crescendo.
     */
    fun fillPcmChunk(
        out: ShortArray,
        startSampleIndex: Long,
        rampDurationMs: Long,
        peakGain: Float = 1.0f,
    ) {
        val base = loopUnitSamples
        val loopLen = base.size
        val silentSamples = (SILENT_LEAD_IN_MS * SAMPLE_RATE) / 1_000L
        val rampMsDouble = rampDurationMs.toDouble()
        val clampedPeak = peakGain.coerceIn(0f, 1f).toDouble()

        for (i in out.indices) {
            val sampleIdx = startSampleIndex + i
            if (sampleIdx < silentSamples) {
                out[i] = 0
                continue
            }
            val elapsedMs = (sampleIdx * 1_000.0) / SAMPLE_RATE
            val gain = rampGainDouble(elapsedMs, rampMsDouble) * clampedPeak
            val activeSample = sampleIdx - silentSamples
            val loopIdx = ((activeSample % loopLen) + loopLen).toInt() % loopLen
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
