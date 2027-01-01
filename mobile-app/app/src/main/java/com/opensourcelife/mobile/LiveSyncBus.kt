package com.opensourcelife.mobile

import android.os.Handler
import android.os.Looper
import java.util.concurrent.CopyOnWriteArraySet

/**
 * Lightweight in-process event bus so Launcher, foreground service, and home screen widgets
 * stay immediately synchronized on stopwatch, hypothesis, and mood changes.
 */
object LiveSyncBus {
    private val main = Handler(Looper.getMainLooper())
    private val timerListeners = CopyOnWriteArraySet<(TimerState) -> Unit>()
    private val hypothesisListeners = CopyOnWriteArraySet<(HypothesisState?) -> Unit>()
    private val moodListeners = CopyOnWriteArraySet<(LatestMoodState?) -> Unit>()

    fun addTimerListener(listener: (TimerState) -> Unit) {
        timerListeners.add(listener)
    }

    fun removeTimerListener(listener: (TimerState) -> Unit) {
        timerListeners.remove(listener)
    }

    fun publishTimer(state: TimerState) {
        if (timerListeners.isEmpty()) return
        val dispatch = {
            for (listener in timerListeners) listener(state)
        }
        if (Looper.myLooper() == Looper.getMainLooper()) dispatch() else main.post(dispatch)
    }

    fun addHypothesisListener(listener: (HypothesisState?) -> Unit) {
        hypothesisListeners.add(listener)
    }

    fun removeHypothesisListener(listener: (HypothesisState?) -> Unit) {
        hypothesisListeners.remove(listener)
    }

    fun publishHypothesis(state: HypothesisState?) {
        if (hypothesisListeners.isEmpty()) return
        val dispatch = {
            for (listener in hypothesisListeners) listener(state)
        }
        if (Looper.myLooper() == Looper.getMainLooper()) dispatch() else main.post(dispatch)
    }

    fun addMoodListener(listener: (LatestMoodState?) -> Unit) {
        moodListeners.add(listener)
    }

    fun removeMoodListener(listener: (LatestMoodState?) -> Unit) {
        moodListeners.remove(listener)
    }

    fun publishMood(state: LatestMoodState?) {
        if (moodListeners.isEmpty()) return
        val dispatch = {
            for (listener in moodListeners) listener(state)
        }
        if (Looper.myLooper() == Looper.getMainLooper()) dispatch() else main.post(dispatch)
    }
}
