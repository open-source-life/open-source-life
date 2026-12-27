import { afterEach, expect, it, vi } from 'vitest';
import { recordingBackup } from './backup';

afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); });

it('rejects an unresponsive database and closes a connection arriving after the deadline', async () => {
	vi.useFakeTimers();
	const close = vi.fn();
	const request = { result: { close }, onsuccess: () => {}, onblocked: () => {} };
	vi.stubGlobal('indexedDB', { open: () => request });
	const outcome = expect(recordingBackup().list()).rejects.toThrow('timed out');
	await vi.advanceTimersByTimeAsync(5000);
	await outcome;
	request.onsuccess();
	expect(close).toHaveBeenCalledOnce();
});

it('reports blocked storage without waiting forever for another tab', async () => {
	const request = { onblocked: () => {} };
	vi.stubGlobal('indexedDB', { open: () => request });
	const outcome = expect(recordingBackup().list()).rejects.toThrow('blocked');
	request.onblocked();
	await outcome;
});
