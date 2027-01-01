import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { isPortraitScreen, QuickRecorder } from './recorder.svelte';
import { AppStore } from '../state/store.svelte';
import { OslApiClient } from '../api/client';
import { FIXTURE_BOOTSTRAP, FIXTURE_STREAMS } from '../api/fixtures';
import { IDBFactory, IDBKeyRange } from 'fake-indexeddb';
import { recordingBackup } from './backup';

class Track extends EventTarget { stop = vi.fn(); }
let tracks = [new Track(), new Track()];
const stream = { getTracks: () => tracks } as unknown as MediaStream;

class Capture {
	static latest: Capture;
	static isTypeSupported = (type: string) => type.includes('webm');
	state = 'inactive';
	mimeType: string;
	onstart?: () => void;
	onstop?: () => void;
	ondataavailable?: (event: { data: Blob }) => void;
	onerror?: () => void;
	constructor(_stream: MediaStream, options?: MediaRecorderOptions) {
		Capture.latest = this;
		this.mimeType = options?.mimeType || 'video/mp4';
	}
	start = vi.fn(() => { this.state = 'recording'; queueMicrotask(() => this.onstart?.()); });
	requestData = vi.fn();
	stop = vi.fn(() => { this.state = 'inactive'; });
	finish(text = 'final chunk') {
		this.ondataavailable?.({ data: new Blob([text], { type: this.mimeType }) });
		this.onstop?.();
	}
}

const getUserMedia = vi.fn();
let recorder: QuickRecorder;

beforeEach(() => {
	vi.stubGlobal('indexedDB', new IDBFactory());
	vi.stubGlobal('IDBKeyRange', IDBKeyRange);
	getUserMedia.mockReset().mockResolvedValue(stream);
	tracks = [new Track(), new Track()];
	vi.stubGlobal('navigator', { mediaDevices: { getUserMedia } });
	vi.stubGlobal('MediaRecorder', Capture);
});
afterEach(() => {
	recorder?.destroy();
	vi.useRealTimers();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

const RAW_AUDIO = { echoCancellation: false, noiseSuppression: false, autoGainControl: false };

describe('quick recording lifecycle', () => {
	it('records front-camera video with sound and waits for final bytes before saving', async () => {
		const save = vi.fn().mockResolvedValue(undefined);
		recorder = new QuickRecorder(save);
		await recorder.start();
		expect(getUserMedia.mock.calls[0][0]).toMatchObject({ audio: RAW_AUDIO, video: { facingMode: 'user' } });
		expect(recorder.state).toBe('recording');
		await recorder.start('audio');
		expect(getUserMedia).toHaveBeenCalledTimes(1);
		recorder.stop();
		expect(recorder.state).toBe('stopping');
		expect(save).not.toHaveBeenCalled();
		Capture.latest.finish();
		await vi.waitFor(() => expect(recorder.state).toBe('idle'));
		const saved = save.mock.calls[0][0];
		expect(await saved.file.text()).toBe('final chunk');
		expect(saved.file.type).toBe('video/webm;codecs=vp8,opus');
		expect(saved.file.name).toMatch(/\.webm$/);
		expect(tracks.every((track) => track.stop.mock.calls.length > 0)).toBe(true);
	});

	it('cancels a pending permission request and releases a stream granted later', async () => {
		let grant!: (stream: MediaStream) => void;
		getUserMedia.mockReturnValue(new Promise((resolve) => { grant = resolve; }));
		recorder = new QuickRecorder(vi.fn());
		const start = recorder.start();
		recorder.stop();
		grant(stream);
		await start;
		expect(recorder.state).toBe('idle');
		expect(recorder.stream).toBeNull();
		expect(tracks.every((track) => track.stop.mock.calls.length > 0)).toBe(true);
	});

	it('keeps failed audio saves available and retries the same file and ID', async () => {
		const save = vi.fn().mockRejectedValueOnce(new Error('Offline')).mockResolvedValue(undefined);
		recorder = new QuickRecorder(save);
		await recorder.start('audio');
		expect(getUserMedia).toHaveBeenCalledWith({ audio: RAW_AUDIO, video: false });
		recorder.stop();
		Capture.latest.finish();
		await vi.waitFor(() => expect(recorder.state).toBe('error'));
		const original = recorder.pending;
		await recorder.start();
		expect(recorder.pending).toBe(original);
		expect(getUserMedia).toHaveBeenCalledTimes(1);
		await recorder.retrySave();
		expect(save.mock.calls[0][0]).toBe(save.mock.calls[1][0]);
		expect(recorder.pending).toBeNull();
		expect(recorder.mode).toBe('video');
	});

	it('preserves interrupted capture for review when a device disconnects', async () => {
		const save = vi.fn().mockResolvedValue(undefined);
		recorder = new QuickRecorder(save);
		await recorder.start();
		tracks[0].dispatchEvent(new Event('ended'));
		expect(recorder.state).toBe('stopping');
		Capture.latest.finish();
		await vi.waitFor(() => expect(recorder.state).toBe('error'));
		expect(save).not.toHaveBeenCalled();
		expect(recorder.pending?.interrupted).toBe(true);
		expect(await recorder.pending?.file.text()).toBe('final chunk');
		await recorder.retrySave();
		expect(save).toHaveBeenCalledOnce();
	});

	it.each(['checkpoint', ''])('drains an in-flight checkpoint (%j) before stopping and includes the final tail', async (chunk) => {
		vi.useFakeTimers();
		const backup = { append: vi.fn().mockResolvedValue(undefined), put: vi.fn().mockResolvedValue(undefined),
			remove: vi.fn().mockResolvedValue(undefined), list: vi.fn().mockResolvedValue([]) };
		const save = vi.fn().mockResolvedValue(undefined);
		recorder = new QuickRecorder(save, backup);
		await recorder.start();
		const capture = Capture.latest;
		expect(capture.start).toHaveBeenCalledWith();
		await vi.advanceTimersByTimeAsync(1000);
		expect(capture.requestData).toHaveBeenCalledTimes(1);
		await vi.advanceTimersByTimeAsync(5000);
		expect(capture.requestData).toHaveBeenCalledTimes(1);
		const stopped = recorder.stop();
		recorder.stop();
		expect(capture.stop).not.toHaveBeenCalled();
		expect(tracks.every((track) => track.stop.mock.calls.length === 0)).toBe(true);
		capture.ondataavailable?.({ data: new Blob([chunk], { type: capture.mimeType }) });
		await vi.advanceTimersByTimeAsync(0);
		expect(capture.stop).toHaveBeenCalledTimes(1);
		expect(save).not.toHaveBeenCalled();
		capture.finish('last seconds');
		await stopped;
		expect(await save.mock.calls[0][0].file.text()).toBe(`${chunk}last seconds`);
		expect(save.mock.calls[0][0].durationMs).toBeCloseTo(6000, -1);
	});

	it('keeps devices and final bytes alive during destruction and delayed backup writes', async () => {
		let finishWrite!: () => void;
		const backup = recordingBackup('destroy-drain');
		const append = backup.append.bind(backup);
		vi.spyOn(backup, 'append').mockImplementation(async (...args) => {
			await new Promise<void>((resolve) => { finishWrite = resolve; });
			await append(...args);
		});
		const save = vi.fn().mockResolvedValue(undefined);
		recorder = new QuickRecorder(save, backup);
		await recorder.start();
		const destroyed = recorder.destroy();
		expect(tracks.every((track) => track.stop.mock.calls.length === 0)).toBe(true);
		expect(save).not.toHaveBeenCalled();
		Capture.latest.finish('complete ending');
		await vi.waitFor(() => expect(finishWrite).toBeTypeOf('function'));
		expect(save).not.toHaveBeenCalled();
		finishWrite();
		await destroyed;
		expect(await save.mock.calls[0][0].file.text()).toBe('complete ending');
		expect(tracks.every((track) => track.stop.mock.calls.length === 1)).toBe(true);
	});

	it('waits for finalization and upload before allowing native close', async () => {
		let uploaded!: () => void;
		const save = vi.fn(() => new Promise<void>((resolve) => { uploaded = resolve; }));
		recorder = new QuickRecorder(save);
		await recorder.start();
		const closed = vi.fn();
		const closing = recorder.prepareToClose().then(closed);
		expect(closed).not.toHaveBeenCalled();
		Capture.latest.finish();
		await vi.waitFor(() => expect(save).toHaveBeenCalledOnce());
		expect(closed).not.toHaveBeenCalled();
		uploaded();
		await closing;
		expect(closed).toHaveBeenCalledWith(true);
	});

	it('refuses native close when neither upload nor durable backup succeeds', async () => {
		const backup = recordingBackup('close-full');
		vi.spyOn(backup, 'put').mockRejectedValue(new Error('Disk full'));
		recorder = new QuickRecorder(vi.fn().mockRejectedValue(new Error('Offline')), backup);
		await recorder.start();
		const closing = recorder.prepareToClose();
		Capture.latest.finish('downloadable');
		expect(await closing).toBe(false);
		expect(await recorder.pending?.file.text()).toBe('downloadable');
	});

	it('reports permission denial and allows a later audio retry', async () => {
		getUserMedia.mockRejectedValueOnce(new DOMException('Denied', 'NotAllowedError'));
		recorder = new QuickRecorder(vi.fn());
		await recorder.start();
		expect(recorder.error).toContain('Allow camera/mic');
		expect(recorder.stream).toBeNull();
		await recorder.start('audio');
		expect(recorder.state).toBe('recording');
	});

	it('prefers unprocessed mic capture and falls back to default constraints on NotReadableError', async () => {
		const ensureMediaAudioRouting = vi.fn();
		vi.stubGlobal('window', { AndroidBridge: { ensureMediaAudioRouting } });
		getUserMedia
			.mockRejectedValueOnce(new DOMException('Could not start audio source', 'NotReadableError'))
			.mockResolvedValueOnce(stream);
		recorder = new QuickRecorder(vi.fn());
		await recorder.start('audio');
		expect(recorder.state).toBe('recording');
		expect(getUserMedia).toHaveBeenCalledTimes(2);
		expect(getUserMedia.mock.calls[0][0]).toEqual({ audio: RAW_AUDIO, video: false });
		expect(getUserMedia.mock.calls[1][0]).toEqual({ audio: true, video: false });
		recorder.stop();
		Capture.latest.finish();
		await vi.waitFor(() => expect(ensureMediaAudioRouting).toHaveBeenCalledTimes(1));
		recorder.destroy();

		getUserMedia
			.mockReset()
			.mockRejectedValueOnce(new DOMException('Could not start audio source', 'NotReadableError'))
			.mockRejectedValueOnce(new DOMException('Could not start video source', 'NotReadableError'))
			.mockRejectedValueOnce(new DOMException('Could not start video source', 'NotReadableError'))
			.mockResolvedValueOnce(stream);
		recorder = new QuickRecorder(vi.fn());
		await recorder.start('video');
		expect(recorder.state).toBe('recording');
		expect(getUserMedia).toHaveBeenCalledTimes(4);
		expect(getUserMedia.mock.calls[0][0]).toEqual({
			audio: RAW_AUDIO,
			video: { facingMode: 'user', width: { ideal: 1280 }, height: { ideal: 720 } }
		});
		expect(getUserMedia.mock.calls[2][0]).toEqual({
			audio: RAW_AUDIO,
			video: true
		});
		expect(getUserMedia.mock.calls[3][0]).toEqual({
			audio: true,
			video: true
		});
	});

	it('matches video capture constraints to portrait vs landscape screen orientation', async () => {
		vi.stubGlobal('screen', { orientation: { type: 'portrait-primary' }, width: 412, height: 915 });
		expect(isPortraitScreen()).toBe(true);
		recorder = new QuickRecorder(vi.fn().mockResolvedValue(undefined));
		await recorder.start('video');
		expect(getUserMedia.mock.calls[0][0]).toEqual({
			audio: RAW_AUDIO,
			video: { facingMode: 'user', width: { ideal: 720 }, height: { ideal: 1280 } }
		});
		recorder.destroy();

		getUserMedia.mockClear();
		vi.stubGlobal('screen', { orientation: { type: 'landscape-primary' }, width: 915, height: 412 });
		expect(isPortraitScreen()).toBe(false);
		recorder = new QuickRecorder(vi.fn().mockResolvedValue(undefined));
		await recorder.start('video');
		expect(getUserMedia.mock.calls[0][0]).toEqual({
			audio: RAW_AUDIO,
			video: { facingMode: 'user', width: { ideal: 1280 }, height: { ideal: 720 } }
		});
		recorder.destroy();

		getUserMedia.mockClear();
		vi.stubGlobal('screen', { width: 390, height: 844 });
		expect(isPortraitScreen()).toBe(true);
		recorder = new QuickRecorder(vi.fn().mockResolvedValue(undefined));
		await recorder.start('video');
		expect(getUserMedia.mock.calls[0][0]).toEqual({
			audio: RAW_AUDIO,
			video: { facingMode: 'user', width: { ideal: 720 }, height: { ideal: 1280 } }
		});
	});

	it('reports hardware busy when all fallback capture attempts throw NotReadableError', async () => {
		getUserMedia.mockRejectedValue(new DOMException('Could not start audio source', 'NotReadableError'));
		recorder = new QuickRecorder(vi.fn());
		await recorder.start('audio');
		expect(recorder.state).toBe('error');
		expect(recorder.error).toBe('Camera or mic is in use.');
		expect(getUserMedia).toHaveBeenCalledTimes(2);
	});

	it('releases devices when recorder construction fails', async () => {
		vi.stubGlobal('MediaRecorder', class extends Capture {
			constructor(stream: MediaStream) { super(stream); throw new Error('Unsupported format'); }
		});
		recorder = new QuickRecorder(vi.fn());
		await recorder.start();
		expect(recorder.state).toBe('error');
		expect(recorder.stream).toBeNull();
		expect(tracks.every((track) => track.stop.mock.calls.length > 0)).toBe(true);
	});

	it('never publishes an empty recording', async () => {
		const save = vi.fn();
		recorder = new QuickRecorder(save);
		await recorder.start();
		recorder.stop();
		Capture.latest.finish('');
		await vi.waitFor(() => expect(recorder.state).toBe('error'));
		expect(save).not.toHaveBeenCalled();
	});

	it('restores a failed save after reopening with the exact file and operation', async () => {
		const backup = recordingBackup('restore-finished');
		const save = vi.fn().mockRejectedValue(new Error('Offline'));
		recorder = new QuickRecorder(save, backup);
		await recorder.start('audio');
		recorder.stop();
		Capture.latest.finish('retained audio');
		await vi.waitFor(() => expect(recorder.state).toBe('error'));
		const id = recorder.pending!.id;
		recorder.destroy();
		const retry = vi.fn().mockResolvedValue(undefined);
		recorder = new QuickRecorder(retry, backup);
		await recorder.restore();
		expect(recorder.pending!.id).toBe(id);
		expect(await recorder.pending!.file.text()).toBe('retained audio');
		expect(recorder.stream).toBeNull();
		await recorder.retrySave();
		expect(await backup.list()).toEqual([]);
		expect(recorder.state).toBe('idle');
	});

	it('checkpoints chunks in order and recovers an interrupted capture without opening devices', async () => {
		const backup = recordingBackup('restore-interrupted');
		recorder = new QuickRecorder(vi.fn(), backup);
		await recorder.start();
		Capture.latest.ondataavailable?.({ data: new Blob(['first'], { type: 'video/webm' }) });
		Capture.latest.ondataavailable?.({ data: new Blob(['last'], { type: 'video/webm' }) });
		await vi.waitFor(async () => expect(await (await backup.list())[0]?.file.text()).toBe('firstlast'));
		recorder.destroy();
		recorder = new QuickRecorder(vi.fn(), backup);
		await recorder.restore();
		expect(recorder.pending!.interrupted).toBe(true);
		expect(recorder.error).toContain('Interrupted recording recovered');
		expect(getUserMedia).toHaveBeenCalledTimes(1);
	});

	it('still uploads when local backup storage is full and retains failed uploads in memory', async () => {
		const backup = recordingBackup('full');
		vi.spyOn(backup, 'append').mockRejectedValue(new DOMException('Full', 'QuotaExceededError'));
		vi.spyOn(backup, 'put').mockRejectedValue(new DOMException('Full', 'QuotaExceededError'));
		const save = vi.fn().mockRejectedValue(new Error('Offline'));
		recorder = new QuickRecorder(save, backup);
		await recorder.start();
		recorder.stop();
		Capture.latest.finish();
		await vi.waitFor(() => expect(recorder.state).toBe('error'));
		expect(save).toHaveBeenCalledOnce();
		expect(recorder.pending!.file.size).toBeGreaterThan(0);
		expect(recorder.error).toContain('before closing');
	});

	it('stops checkpointing after a storage failure without dropping any original chunks', async () => {
		const backup = recordingBackup('checkpoint-failed');
		const append = vi.spyOn(backup, 'append').mockRejectedValue(new Error('Storage unavailable'));
		const save = vi.fn().mockResolvedValue(undefined);
		recorder = new QuickRecorder(save, backup);
		await recorder.start();
		for (const part of ['first', 'middle', 'later']) {
			Capture.latest.ondataavailable?.({ data: new Blob([part], { type: 'video/webm' }) });
		}
		const stopped = recorder.stop();
		Capture.latest.finish('tail');
		await stopped;
		expect(append).toHaveBeenCalledTimes(1);
		expect(await save.mock.calls[0][0].file.text()).toBe('firstmiddlelatertail');
	});
});

describe('shared recording save', () => {
	it('uploads recordings directly to Wiki Inbox folder with timestamp names and retries the same path after a failed save', async () => {
		const api = new OslApiClient();
		const store = new AppStore(api);
		recorder = store.recorder;
		store.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		store.streams = structuredClone(FIXTURE_STREAMS);
		const putFile = vi
			.spyOn(api, 'putWikiFile')
			.mockRejectedValueOnce(new Error('Response lost'))
			.mockResolvedValue({
				file: { path: 'Inbox/2026-12-28-23-35-27.webm', name: '2026-12-28-23-35-27.webm', is_dir: false, size: 10, mime: 'audio/webm' }
			});
		await recorder.start('audio');
		expect(recorder.state).toBe('recording');
		recorder.stop();
		Capture.latest.finish();
		await vi.waitFor(() => expect(recorder.state).toBe('error'));
		await recorder.retrySave();
		expect(putFile).toHaveBeenCalledTimes(2);
		expect(putFile.mock.calls[0][0]).toBe(putFile.mock.calls[1][0]);
		expect(putFile.mock.calls[0][0]).toMatch(/^Inbox\/\d{4}-\d{2}-\d{2}-\d{2}-\d{2}-\d{2}\.webm$/);
		expect(recorder.state).toBe('idle');
		expect(recorder.pending).toBeNull();
		store.destroy();
	});

	it.each(['requesting', 'recording', 'stopping', 'saving', 'error'] as const)('keeps sidebar navigation responsive while %s', (state) => {
		const store = new AppStore();
		recorder = store.recorder;
		store.openSidebar({ kind: 'search' });
		store.openSidebar({ kind: 'collection', streamId: 'notes' });
		recorder.state = state;
		if (state === 'error') recorder.pending = { id: 'pending', mode: 'audio', startedAt: new Date().toISOString(), durationMs: 1,
			file: new File(['audio'], 'audio.webm', { type: 'audio/webm' }) };
		store.openSidebar({ kind: 'sync' });
		expect(store.sidebar).toEqual({ kind: 'sync' });
		store.openSidebar({ kind: 'item', itemId: 'item-1' });
		expect(store.sidebar).toEqual({ kind: 'item', itemId: 'item-1' });
		store.goBackSidebar();
		expect(store.sidebar).toEqual({ kind: 'sync' });
		store.closeSidebar();
		expect(store.sidebar.kind).toBe('closed');
		store.destroy();
	});

	it('discards a pending recovered recording, removes its backup, and surfaces any next backup', async () => {
		const backup = recordingBackup('discard-pending');
		await backup.put({
			id: 'rec-1',
			mode: 'audio',
			startedAt: '2026-12-28T10:00:00.000Z',
			durationMs: 3000,
			file: new File(['first'], '2026-12-28-10-00-00.m4a', { type: 'audio/mp4' })
		});
		await backup.put({
			id: 'rec-2',
			mode: 'audio',
			startedAt: '2026-12-28T10:05:00.000Z',
			durationMs: 5000,
			file: new File(['second'], '2026-12-28-10-05-00.m4a', { type: 'audio/mp4' })
		});
		recorder = new QuickRecorder(vi.fn(), backup);
		await recorder.restore();
		expect(recorder.pending?.id).toBe('rec-1');
		await recorder.discardPending();
		expect(recorder.pending?.id).toBe('rec-2');
		expect((await backup.list()).map((r) => r.id)).toEqual(['rec-2']);
		await recorder.discardPending();
		expect(recorder.pending).toBeNull();
		expect(recorder.state).toBe('idle');
		expect(await backup.list()).toEqual([]);
	});

	it('does not request capture for a visitor or when uploads are disabled', () => {
		const store = new AppStore();
		recorder = store.recorder;
		store.streams = FIXTURE_STREAMS;
		store.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: false };
		store.startRecording();
		expect(getUserMedia).not.toHaveBeenCalled();
		store.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true, capabilities: { ...FIXTURE_BOOTSTRAP.capabilities, media_upload: false } };
		store.startRecording();
		expect(getUserMedia).not.toHaveBeenCalled();
		store.destroy();
	});
});
