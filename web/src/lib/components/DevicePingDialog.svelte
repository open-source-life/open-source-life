<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import type { DevicePing } from '../api/types';
	import { appStore } from '../state/store.svelte';
	import Progress from './Progress.svelte';

	interface Props {
		onActionPath?: (path: string) => void;
	}

	let { onActionPath }: Props = $props();

	const isAndroidShell =
		typeof navigator !== 'undefined' && navigator.userAgent.includes('open-source-life-android/');

	let dialogEl: HTMLDialogElement | undefined = $state();
	let activePing = $state<DevicePing | null>(null);
	let deadlineMs = $state(0);
	let totalDurationMs = $state(0);
	let remainingPct = $state(100);
	let responding = $state(false);

	const handledIds = new Set<string>();
	let syncAbort: AbortController | null = null;
	let progressTimer: ReturnType<typeof setInterval> | null = null;
	let chimeTimer: ReturnType<typeof setInterval> | null = null;
	let audioCtx: AudioContext | null = null;
	let chimeStartedAt = 0;
	let browserNotification: Notification | null = null;

	function closeBrowserNotification() {
		if (!browserNotification) return;
		try {
			browserNotification.close();
		} catch {
			// Ignore close errors in restricted environments.
		}
		browserNotification = null;
	}

	function postBrowserNotification(ping: DevicePing) {
		closeBrowserNotification();
		if (isAndroidShell || typeof window === 'undefined' || typeof window.Notification !== 'function') {
			return;
		}
		if (window.Notification.permission !== 'granted') return;
		const title = ping.caller?.trim() || 'Open Source Life';
		const body = ping.message?.trim() || ping.title?.trim() || 'Check-in';
		try {
			const notif = new window.Notification(title, {
				body,
				tag: ping.id,
				requireInteraction: true
			});
			notif.onclick = () => {
				try {
					window.focus();
				} catch {
					// Ignore focus errors when blocked by browser.
				}
				notif.close();
			};
			browserNotification = notif;
		} catch {
			// Ignore environments where Notification constructor is unsupported (e.g. Android WebView/SW-only).
		}
	}

	function stopAudioAndTimers() {
		if (progressTimer) {
			clearInterval(progressTimer);
			progressTimer = null;
		}
		if (chimeTimer) {
			clearInterval(chimeTimer);
			chimeTimer = null;
		}
		if (audioCtx) {
			void audioCtx.close().catch(() => {});
			audioCtx = null;
		}
	}

	function playChimePulse() {
		if (typeof window === 'undefined') return;
		const AudioCtor =
			window.AudioContext ||
			(window as Window & { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
		if (!AudioCtor) return;
		try {
			if (!audioCtx) audioCtx = new AudioCtor();
			if (audioCtx.state === 'suspended') {
				void audioCtx.resume().catch(() => {});
			}
			const elapsedMs = Date.now() - chimeStartedAt;
			if (elapsedMs < 3000) return; // Match Android's 3s silent lead-in
			const ramp = Math.min(1, Math.max(0.06, (elapsedMs - 3000) / 60_000));
			const peak = 0.04 + 0.16 * ramp * ramp;
			const now = audioCtx.currentTime;

			for (const [freq, delay] of [
				[523.25, 0],
				[659.25, 0.14]
			] as const) {
				const osc = audioCtx.createOscillator();
				const gain = audioCtx.createGain();
				osc.type = 'sine';
				osc.frequency.setValueAtTime(freq, now + delay);
				gain.gain.setValueAtTime(0.0001, now + delay);
				gain.gain.exponentialRampToValueAtTime(peak, now + delay + 0.05);
				gain.gain.exponentialRampToValueAtTime(0.0001, now + delay + 0.45);
				osc.connect(gain);
				gain.connect(audioCtx.destination);
				osc.start(now + delay);
				osc.stop(now + delay + 0.48);
			}
		} catch {
			// Audio playback may be blocked until user interaction; visual modal still works.
		}
	}

	function clearActive(markHandled: boolean) {
		if (markHandled && activePing) {
			handledIds.add(activePing.id);
		}
		activePing = null;
		deadlineMs = 0;
		totalDurationMs = 0;
		remainingPct = 0;
		closeBrowserNotification();
		stopAudioAndTimers();
	}

	function remainingMsFor(ping: DevicePing, nowMs: number): number {
		if (!ping.active || ping.status !== 'ringing') return 0;
		const configuredMs = Math.max(3, ping.duration_seconds ?? 120) * 1000;
		const expMs = ping.expires_at ? Date.parse(ping.expires_at) : NaN;
		if (!Number.isFinite(expMs)) return configuredMs;
		const untilExp = expMs - nowMs;
		if (untilExp <= 0) return 0;
		return Math.min(configuredMs, untilExp);
	}

	function startPresenting(ping: DevicePing, nowMs: number) {
		const durMs = remainingMsFor(ping, nowMs);
		if (durMs <= 0) return;
		stopAudioAndTimers();
		activePing = ping;
		totalDurationMs = durMs;
		deadlineMs = nowMs + durMs;
		remainingPct = 100;
		chimeStartedAt = nowMs;
		postBrowserNotification(ping);

		progressTimer = setInterval(() => {
			const left = deadlineMs - Date.now();
			if (left <= 0) {
				clearActive(true);
				return;
			}
			remainingPct = Math.max(0, Math.min(100, Math.round((left / totalDurationMs) * 100)));
		}, 200);

		chimeTimer = setInterval(playChimePulse, 2400);
	}

	async function syncActivePings() {
		if (isAndroidShell || !appStore.ready || !appStore.isOwner) return;
		syncAbort?.abort();
		const ctrl = new AbortController();
		syncAbort = ctrl;
		try {
			const res = await appStore.api.getActivePings(ctrl.signal);
			if (ctrl.signal.aborted) return;
			const nowMs = Date.now();
			const ringing = (res.items || []).filter(
				(p) => p.active && p.status === 'ringing' && remainingMsFor(p, nowMs) > 0
			);
			if (activePing && !ringing.some((p) => p.id === activePing!.id)) {
				clearActive(true);
			}
			const next = ringing.find((p) => !handledIds.has(p.id));
			if (!next || activePing?.id === next.id) return;
			startPresenting(next, nowMs);
		} catch {
			// Ignore transient offline errors while syncing active calls.
		}
	}

	let promptText = $derived(activePing?.message?.trim() || activePing?.title?.trim() || 'Check-in');
	let callerText = $derived(activePing?.caller?.trim() || 'Open Source Life');
	let options = $derived.by(() => {
		const raw = activePing?.options ?? [];
		return raw.length >= 2 ? raw : ['OK', 'Dismiss'];
	});

	$effect(() => {
		if (isAndroidShell) return;
		void appStore.pingRefreshSignal;
		if (appStore.ready && appStore.isOwner) {
			void syncActivePings();
		} else if (activePing) {
			clearActive(false);
		}
	});

	$effect(() => {
		if (!dialogEl) return;
		if (activePing) {
			if (!dialogEl.open) dialogEl.showModal();
		} else if (dialogEl.open) {
			dialogEl.close();
		}
	});

	onMount(() => {
		if (isAndroidShell) return;
		const onWake = () => {
			if (typeof document !== 'undefined' && document.hidden) return;
			void syncActivePings();
		};
		document.addEventListener('visibilitychange', onWake);
		window.addEventListener('focus', onWake);
		return () => {
			document.removeEventListener('visibilitychange', onWake);
			window.removeEventListener('focus', onWake);
		};
	});

	onDestroy(() => {
		syncAbort?.abort();
		closeBrowserNotification();
		stopAudioAndTimers();
	});

	async function handleSelectOption(option: string, index: number) {
		const ping = activePing;
		if (!ping || responding) return;
		responding = true;
		const actionPath =
			index === 0 &&
			typeof ping.action_path === 'string' &&
			ping.action_path.startsWith('/') &&
			!ping.action_path.startsWith('//')
				? ping.action_path
				: '';
		clearActive(true);
		if (actionPath) {
			// Invoke synchronously inside the user click gesture so recording/focus work cleanly.
			onActionPath?.(actionPath);
		}
		try {
			await appStore.api.respondDevicePing(ping.id, {
				status: 'acknowledged',
				selected_option: option,
				device: appStore.api.isDesktopApp() ? 'Desktop' : 'Web'
			});
		} catch {
			// Still honor user choice locally if offline.
		} finally {
			responding = false;
		}
	}

	async function handleDismiss() {
		const ping = activePing;
		if (!ping || responding) return;
		responding = true;
		clearActive(true);
		try {
			await appStore.api.respondDevicePing(ping.id, {
				status: 'dismissed',
				device: appStore.api.isDesktopApp() ? 'Desktop' : 'Web'
			});
		} catch {
			// Ignore transient error on dismiss.
		} finally {
			responding = false;
		}
	}
</script>

{#if !isAndroidShell}
	<dialog
		bind:this={dialogEl}
		class="ping-dialog"
		aria-labelledby="ping-dialog-prompt"
		oncancel={(e) => {
			e.preventDefault();
			void handleDismiss();
		}}
	>
		{#if activePing}
			<p class="ping-caller">{callerText}</p>
			<h2 id="ping-dialog-prompt" class="ping-prompt">{promptText}</h2>
			<div class="ping-progress">
				<Progress value={remainingPct} />
			</div>
			<div class="ping-options">
				{#each options as opt, index (opt)}
					<button
						type="button"
						class="btn ping-option-btn"
						class:btn-primary={index === 0}
						class:btn-subtle={index !== 0}
						disabled={responding}
						onclick={() => void handleSelectOption(opt, index)}
					>
						{opt}
					</button>
				{/each}
			</div>
		{/if}
	</dialog>
{/if}

<style>
	.ping-dialog {
		pointer-events: auto;
		width: min(26rem, calc(100vw - 24px));
		padding: 24px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-surface);
		color: var(--text-primary);
		box-shadow: var(--shadow-lg);
	}

	.ping-dialog:modal {
		display: flex;
		flex-direction: column;
		gap: 14px;
		animation: ping-dialog-in var(--motion-spatial-default);
	}

	.ping-dialog::backdrop {
		background: var(--bg-scrim);
	}

	@keyframes ping-dialog-in {
		from {
			opacity: 0;
			transform: translate3d(0, 14px, 0) scale(0.96);
		}
		to {
			opacity: 1;
			transform: translate3d(0, 0, 0) scale(1);
		}
	}

	.ping-caller {
		margin: 0;
		font-size: 13px;
		font-weight: 600;
		color: var(--text-secondary);
	}

	.ping-prompt {
		margin: 0;
		font-size: 1.45rem;
		font-weight: 650;
		line-height: 1.25;
		letter-spacing: -0.02em;
	}

	.ping-progress {
		margin: 4px 0 6px;
	}

	.ping-options {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.ping-option-btn {
		width: 100%;
		min-height: 48px;
		justify-content: center;
		border-radius: var(--radius-pill);
		font-size: 15px;
		font-weight: 600;
	}

	@media (prefers-reduced-motion: reduce) {
		.ping-dialog:modal {
			animation: none;
		}
	}
</style>
