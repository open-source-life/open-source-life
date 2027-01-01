<script lang="ts">
	import { appStore } from '../state/store.svelte';
	import ConfirmSheet from './ConfirmSheet.svelte';
	import Icon from './Icon.svelte';
	import Progress from './Progress.svelte';

	const recorder = appStore.recorder;
	let preview = $state<HTMLVideoElement>();
	let discardSheet = $state<ConfirmSheet>();
	let downloadUrl = $state('');
	let previewRatio = $state<number | null>(null);
	let savedRatio = $state<number | null>(null);
	let elapsed = $derived(
		`${Math.floor(recorder.elapsedMs / 60000)}:${String(Math.floor(recorder.elapsedMs / 1000) % 60).padStart(2, '0')}`
	);
	let savePct = $derived(Math.max(4, Math.min(100, Math.round(recorder.progress * 100))));

	function readVideoRatio(el: HTMLVideoElement | null | undefined): number | null {
		if (!el || el.videoWidth <= 0 || el.videoHeight <= 0) return null;
		return el.videoWidth / el.videoHeight;
	}

	$effect(() => {
		const stream = recorder.stream;
		const settings = stream?.getVideoTracks?.()[0]?.getSettings?.();
		previewRatio =
			settings?.width && settings?.height ? settings.width / settings.height : null;
		if (preview) {
			preview.srcObject = stream;
			if (stream) void preview.play().catch(() => {});
		}
	});

	$effect(() => {
		const url = recorder.pending ? URL.createObjectURL(recorder.pending.file) : '';
		downloadUrl = url;
		savedRatio = null;
		return () => {
			if (url) URL.revokeObjectURL(url);
		};
	});
</script>

{#if recorder.needsAttention}
	<section
		class="surface-card recorder"
		class:is-recording={recorder.state === 'recording'}
		aria-label="Recording"
	>
		{#if recorder.stream && recorder.mode === 'video'}
			<video
				bind:this={preview}
				class:is-portrait={previewRatio !== null && previewRatio < 1}
				style:aspect-ratio={previewRatio ? String(previewRatio) : undefined}
				onloadedmetadata={(e) => {
					const ratio = readVideoRatio(e.currentTarget);
					if (ratio) previewRatio = ratio;
				}}
				onresize={(e) => {
					const ratio = readVideoRatio(e.currentTarget);
					if (ratio) previewRatio = ratio;
				}}
				autoplay
				muted
				playsinline
				aria-label="Camera preview"
			></video>
		{:else if recorder.pending && recorder.state === 'error'}
			{#if recorder.pending.mode === 'video'}
				<video
					class="saved-preview"
					class:is-portrait={savedRatio !== null && savedRatio < 1}
					style:aspect-ratio={savedRatio ? String(savedRatio) : undefined}
					onloadedmetadata={(e) => {
						const ratio = readVideoRatio(e.currentTarget);
						if (ratio) savedRatio = ratio;
					}}
					src={downloadUrl}
					controls
					playsinline
					preload="metadata"
				>
					<track kind="captions" />
				</video>
			{:else}
				<audio src={downloadUrl} controls preload="metadata"></audio>
			{/if}
		{/if}

		<div class="rec-row">
			{#if recorder.state === 'recording' || recorder.state === 'stopping'}
				<span class="rec-status tabular">
					<span class="status-dot dot-danger" class:is-pulsing={recorder.state === 'recording'}></span>
					<strong>{elapsed}</strong>
				</span>
				<button
					type="button"
					class="btn btn-danger rec-stop"
					disabled={recorder.state === 'stopping'}
					onclick={() => recorder.stop()}
				>
					<Icon name="square" size={13} />
					<span>{recorder.state === 'stopping' ? 'Stopping…' : 'Stop'}</span>
				</button>
			{:else if recorder.state === 'requesting'}
				<span class="hint-text" role="status">Starting {recorder.mode}…</span>
				<button type="button" class="btn btn-subtle" onclick={() => recorder.stop()}>
					Cancel
				</button>
			{:else if recorder.state === 'recovering'}
				<span class="hint-text" role="status">Checking recordings…</span>
			{:else if recorder.state === 'saving'}
				<div class="rec-saving" role="status">
					<span class="hint-text tabular">Saving… {savePct}%</span>
					<Progress value={savePct} />
				</div>
			{:else if recorder.pending}
				<div class="rec-actions">
					<button
						type="button"
						class="btn btn-subtle btn-icon"
						aria-label="Discard recording"
						title="Discard recording"
						onclick={() => discardSheet?.requestExit(() => void recorder.discardPending())}
					>
						<Icon name="trash" size={16} />
					</button>
					<a
						class="btn btn-subtle btn-icon rec-dl"
						href={downloadUrl}
						download={recorder.pending.file.name}
						aria-label="Download"
						title="Download"
					>
						<Icon name="download" size={16} />
					</a>
					<button type="button" class="btn btn-primary" onclick={() => recorder.retrySave()}>
						{recorder.pending.interrupted ? 'Save' : 'Retry'}
					</button>
				</div>
			{:else}
				<button type="button" class="btn btn-subtle" onclick={() => appStore.startRecording(recorder.mode)}>
					Try again
				</button>
				<button
					type="button"
					class="btn btn-icon"
					aria-label="Dismiss recorder error"
					onclick={() => recorder.dismiss()}
				>
					<Icon name="x" size={16} />
				</button>
			{/if}
		</div>

		{#if recorder.error}
			<div class="notice-error" role="alert">{recorder.error}</div>
		{/if}
	</section>
{/if}

<ConfirmSheet
	bind:this={discardSheet}
	active={Boolean(recorder.pending)}
	title="Discard recording?"
	message="This unsaved recording will be permanently removed from this device."
	dirty={true}
	confirmLabel="Discard"
	cancelLabel="Keep"
/>

<style>
	.recorder {
		margin-bottom: 16px;
	}
	.recorder.is-recording {
		outline: 1px solid var(--tone-danger-border);
		outline-offset: -1px;
	}
	video {
		display: block;
		width: 100%;
		max-height: min(240px, 36dvh);
		aspect-ratio: 16 / 9;
		object-fit: contain;
		border-radius: var(--radius-md);
		background: var(--bg-inset);
		transform: scaleX(-1);
		margin: 0 auto 12px;
	}
	video.is-portrait {
		width: auto;
		max-width: 100%;
		max-height: min(360px, 48dvh);
	}
	video.saved-preview {
		transform: none;
	}
	audio {
		width: 100%;
		margin-bottom: 12px;
	}
	.rec-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 12px;
	}
	.rec-status {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		font-size: 15px;
	}
	.rec-status strong {
		font-size: 17px;
		font-weight: 600;
	}
	.rec-stop {
		font-weight: 600;
	}
	.rec-saving {
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.rec-saving :global(.dz-progress) {
		max-width: none;
		height: 6px;
	}
	.rec-actions {
		width: 100%;
		display: flex;
		justify-content: flex-end;
		gap: 10px;
	}
	.rec-dl {
		text-decoration: none;
	}
</style>
