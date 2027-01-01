import { createStableItemId } from '../api/client';
import { ensureNativeMediaAudioRouting } from '../platform/settings';
import { recordingBackup, recordingFile, type RecordingBackup } from './backup';

export type RecordingMode = 'video' | 'audio';
export interface Recording {
	id: string;
	mode: RecordingMode;
	startedAt: string;
	durationMs: number;
	file: File;
	interrupted?: boolean;
}

// Same browser formats as the Open Source Life plugin. WebM avoids Chromium's MP4 muxer
// issues; WebKit can fall back to MP4. Never guess a container from the mode.
const formats = {
	video: ['video/webm;codecs=vp8,opus', 'video/webm', 'video/mp4'],
	audio: ['audio/mp4', 'audio/webm;codecs=opus', 'audio/webm', 'audio/ogg;codecs=opus']
};

/**
 * Detects whether the physical display is currently in portrait orientation.
 * Uses `screen.orientation` / `screen` dimensions rather than `window.inner*`
 * so a narrow desktop browser window still requests landscape webcam frames.
 */
export function isPortraitScreen(): boolean {
	const orientationType = globalThis.screen?.orientation?.type;
	if (typeof orientationType === 'string' && orientationType.length > 0) {
		return orientationType.startsWith('portrait');
	}
	const width = globalThis.screen?.width ?? 0;
	const height = globalThis.screen?.height ?? 0;
	if (width > 0 && height > 0 && width !== height) {
		return height > width;
	}
	return false;
}

function captureError(error: unknown): string {
	if (error instanceof Error) {
		if (error.name === 'NotAllowedError') return 'Allow camera/mic access and retry.';
		if (error.name === 'NotFoundError') return 'No camera or mic found.';
		if (error.name === 'NotReadableError') return 'Camera or mic is in use.';
		return error.message;
	}
	return 'Recording failed.';
}

/** One capture session, independent of sidebar navigation. */
export class QuickRecorder {
	state = $state<'idle' | 'recovering' | 'requesting' | 'recording' | 'stopping' | 'saving' | 'error'>('idle');
	mode = $state<RecordingMode>('video');
	stream = $state.raw<MediaStream | null>(null);
	pending = $state.raw<Recording | null>(null);
	error = $state('');
	elapsedMs = $state(0);
	progress = $state(0);
	busy = $derived(['recovering', 'requesting', 'recording', 'stopping', 'saving'].includes(this.state));
	needsAttention = $derived(this.state !== 'idle' && this.state !== 'recovering');
	private media: MediaRecorder | null = null;
	private timer?: ReturnType<typeof setInterval>;
	private checkpointTimer?: ReturnType<typeof setTimeout>;
	private fetching = false;
	private finishCapture: Promise<void> = Promise.resolve();
	private saving: Promise<void> = Promise.resolve();
	private request = 0;
	private disposed = false;
	private stoppedAt = 0;
	private writes = Promise.resolve();
	private backedUp = false;
	private completed = new Set<string>();

	constructor(private save: (recording: Recording, progress: (fraction: number) => void) => Promise<void>,
		private backup: RecordingBackup = recordingBackup()) {}

	async restore() {
		if (this.busy || this.pending || this.disposed) return;
		this.state = 'recovering';
		try {
			const recordings = await this.backup.list();
			this.pending = recordings.find((recording) => !this.completed.has(recording.id)) ?? null;
			if (this.pending) {
				this.mode = this.pending.mode;
				this.elapsedMs = this.pending.durationMs;
				this.backedUp = true;
				this.error = this.pending.interrupted
					? 'Interrupted recording recovered. Preview before saving.'
					: 'Unsaved recording recovered.';
			}
		} catch { /* Capture/upload still work when local browser storage is unavailable. */ }
		this.state = this.pending ? 'error' : 'idle';
	}

	async backupPending() {
		if (!this.pending) return;
		try { await this.backup.put(this.pending); this.backedUp = true; }
		catch { this.backedUp = false; }
	}

	async start(mode: RecordingMode = 'video') {
		if (this.busy || this.pending || this.disposed) return;
		this.mode = mode;
		this.error = '';
		this.elapsedMs = 0;
		this.stoppedAt = 0;
		this.backedUp = false;
		this.fetching = false;
		this.writes = Promise.resolve();
		this.state = 'requesting';
		const request = ++this.request;
		try {
			if (!globalThis.navigator?.mediaDevices?.getUserMedia || typeof MediaRecorder === 'undefined') {
				throw new Error('Requires HTTPS or localhost.');
			}
			const stream = await this.openStream(mode, request);
			if (request !== this.request || this.disposed) {
				stream.getTracks().forEach((track) => track.stop());
				return;
			}
			this.stream = stream;
			const mimeType = formats[mode].find((type) => MediaRecorder.isTypeSupported(type));
			const media = new MediaRecorder(stream, mimeType ? { mimeType } : undefined);
			this.media = media;
			let finished!: () => void;
			this.finishCapture = new Promise<void>((resolve) => { finished = resolve; });
			let interrupted = false;
			let checkpointFailed = false;
			const chunks: Blob[] = [];
			const id = createStableItemId('recording');
			let startedAt = new Date().toISOString();
			let started = performance.now();
			media.onstart = () => {
				if (this.state !== 'requesting') return;
				startedAt = new Date().toISOString();
				started = performance.now();
				this.state = 'recording';
				this.timer = setInterval(() => { this.elapsedMs = performance.now() - started; }, 250);
				this.scheduleCheckpoint(media);
			};
			media.ondataavailable = (event) => {
				if (this.media !== media) return;
				// Even an empty response completes a request. Never overlap a fetch
				// with stop: older WebKit drops the encoder's final bytes in that race.
				this.fetching = false;
				if (this.state === 'stopping') {
					this.checkpointTimer = setTimeout(() => this.stop(), 0);
				} else {
					this.scheduleCheckpoint(media);
				}
				if (!event.data.size) return;
				const index = chunks.push(event.data) - 1;
				const checkpoint = { id, mode, startedAt, durationMs: Math.max(0, (this.stoppedAt || performance.now()) - started),
					mime: media.mimeType || event.data.type || mimeType || '' };
				this.writes = this.writes.then(() => {
					// After a storage failure retain the original in memory. Do not
					// queue repeated stalled writes or create a backup with chunk gaps.
					if (!checkpointFailed) return this.backup.append(checkpoint, event.data, index);
				}).catch(() => {
					checkpointFailed = true;
					this.error = 'Local backup unavailable. Keep open until saved.';
				});
			};
			media.onerror = () => {
				if (this.media !== media) return;
				interrupted = true;
				this.error = 'Capture interrupted. Saving…';
				this.stop();
			};
			media.onstop = async () => {
				if (this.media !== media) return;
				interrupted ||= this.state !== 'stopping';
				this.stoppedAt ||= performance.now();
				this.state = 'stopping';
				this.release();
				try {
					await this.writes;
					const type = media.mimeType || chunks.find((chunk) => chunk.type)?.type || mimeType;
					if (!type || !chunks.length) {
						this.error = 'Nothing captured.';
						this.state = 'error';
						return;
					}
					this.pending = {
						id, mode, startedAt,
						...(interrupted ? { interrupted: true } : {}),
						durationMs: Math.max(0, this.stoppedAt - started),
						file: recordingFile(chunks, mode, startedAt, type)
					};
					chunks.length = 0;
					this.elapsedMs = this.pending.durationMs;
					if (interrupted) {
						await this.backupPending();
						this.error = 'Recording interrupted. Preview before saving.';
						this.state = 'error';
					} else {
						await this.retrySave();
					}
				} catch (error) {
					this.error = captureError(error);
					this.state = 'error';
				} finally { finished(); }
			};
			for (const track of stream.getTracks()) {
				track.addEventListener('ended', () => {
					if (this.media !== media) return;
					interrupted = true;
					this.error = 'Device disconnected. Saving…';
					this.stop();
				}, { once: true });
			}
			// Own the checkpoint cadence so stop can drain an in-flight request.
			// Built-in timeslices provide no way to know when that fetch starts.
			try { media.start(); } catch (error) { finished(); throw error; }
		} catch (error) {
			if (request !== this.request || this.disposed) return;
			this.release();
			this.error = captureError(error);
			this.state = 'error';
		}
	}

	private async openStream(mode: RecordingMode, request: number): Promise<MediaStream> {
		// Prefer unprocessed mic capture (`NO_EFFECTS`) first: on Android WebView, default
		// `audio: true` enables WebRTC echo cancellation (VOICE_COMMUNICATION /
		// MODE_IN_COMMUNICATION), which routes subsequent playback to the phone earpiece
		// instead of the speaker and can fail with NotReadableError. Fall back to default
		// `audio: true` only if a browser rejects explicit audio processing constraints.
		const rawAudio: MediaTrackConstraints = {
			echoCancellation: false,
			noiseSuppression: false,
			autoGainControl: false
		};
		const portrait = isPortraitScreen();
		const idealVideo: MediaTrackConstraints = {
			facingMode: 'user',
			width: { ideal: portrait ? 720 : 1280 },
			height: { ideal: portrait ? 1280 : 720 }
		};
		const attempts: MediaStreamConstraints[] = mode === 'video'
			? [
				{ audio: rawAudio, video: idealVideo },
				{ audio: rawAudio, video: { facingMode: 'user' } },
				{ audio: rawAudio, video: true },
				{ audio: true, video: true }
			]
			: [
				{ audio: rawAudio, video: false },
				{ audio: true, video: false }
			];
		let lastError: unknown;
		for (const constraints of attempts) {
			try {
				return await navigator.mediaDevices.getUserMedia(constraints);
			} catch (error) {
				lastError = error;
				if (request !== this.request || this.disposed) throw error;
				if (!(error instanceof Error) || !['NotReadableError', 'OverconstrainedError'].includes(error.name)) {
					throw error;
				}
			}
		}
		throw lastError;
	}

	private scheduleCheckpoint(media: MediaRecorder) {
		clearTimeout(this.checkpointTimer);
		if (media.state !== 'recording' || this.state !== 'recording') return;
		this.checkpointTimer = setTimeout(() => {
			if (this.media !== media || media.state !== 'recording' || this.fetching) return;
			this.fetching = true;
			try { media.requestData(); }
			catch {
				this.fetching = false;
				this.error = 'Checkpoint failed. Saving…';
				this.stop();
			}
		}, 1000);
	}

	stop(): Promise<void> {
		clearTimeout(this.checkpointTimer);
		if (this.media && this.media.state !== 'inactive') {
			// Exclude asynchronous muxer finalization from the capture duration.
			this.stoppedAt ||= performance.now();
			this.state = 'stopping';
			clearInterval(this.timer);
			if (!this.fetching) this.media.stop(); // final dataavailable, then onstop
		} else if (this.state === 'requesting' && !this.media) {
			++this.request;
			this.state = 'idle';
		}
		return this.finishCapture;
	}

	retrySave(): Promise<void> {
		if (this.state === 'saving') return this.saving;
		this.saving = this.savePending();
		return this.saving;
	}

	private async savePending() {
		if (!this.pending || this.state === 'saving') return;
		this.state = 'saving';
		this.progress = 0;
		try {
			await this.backupPending();
			await this.save(this.pending, (fraction) => { this.progress = fraction; });
			this.completed.add(this.pending.id);
			await this.backup.remove(this.pending.id).catch(() => {});
			this.pending = null;
			this.error = '';
			this.state = 'idle';
			this.mode = 'video';
			await this.restore();
		} catch (error) {
			this.error = `${captureError(error)} ${this.backedUp ? 'Backed up locally. Retry or download.' : 'Still in memory. Retry or download before closing.'}`;
			this.state = 'error';
		}
	}

	dismiss() {
		if (this.busy || this.pending) return;
		this.error = '';
		this.state = 'idle';
	}

	async discardPending(): Promise<void> {
		if (this.busy || !this.pending) return;
		const id = this.pending.id;
		this.completed.add(id);
		await this.backup.remove(id).catch(() => {});
		this.pending = null;
		this.error = '';
		this.elapsedMs = 0;
		this.progress = 0;
		this.state = 'idle';
		this.mode = 'video';
		await this.restore();
	}

	private release() {
		clearInterval(this.timer);
		clearTimeout(this.checkpointTimer);
		this.media = null;
		const hadStream = this.stream !== null;
		this.stream?.getTracks().forEach((track) => track.stop());
		this.stream = null;
		if (hadStream) ensureNativeMediaAudioRouting();
	}

	async prepareToClose(): Promise<boolean> {
		await this.stop();
		await this.saving;
		// A failed upload is safe to recover only after the complete file is durable.
		return !this.busy && (!this.pending || this.backedUp);
	}

	destroy(): Promise<void> {
		this.disposed = true;
		++this.request;
		// Keep devices alive until the encoder delivers its final data and stop.
		return this.stop();
	}
}
