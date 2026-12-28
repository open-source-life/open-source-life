import { formatWikiTimestamp } from '../wiki/tree';
import type { Recording, RecordingMode } from './recorder.svelte';

export interface CaptureCheckpoint {
	id: string;
	mode: RecordingMode;
	startedAt: string;
	durationMs: number;
	mime: string;
}

export interface RecordingBackup {
	append(checkpoint: CaptureCheckpoint, chunk: Blob, index: number): Promise<void>;
	put(recording: Recording): Promise<void>;
	remove(id: string): Promise<void>;
	list(): Promise<Recording[]>;
}

export function recordingFile(chunks: BlobPart[], mode: RecordingMode, startedAt: string, mime: string): File {
	const ext = mime.includes('mp4') ? (mode === 'audio' ? 'm4a' : 'mp4') : mime.includes('ogg') ? 'ogg' : 'webm';
	return new File(chunks, `${formatWikiTimestamp(startedAt)}.${ext}`, { type: mime, lastModified: Date.parse(startedAt) });
}

const chunkRange = (id: string) => IDBKeyRange.bound([id, 0], [id, Number.MAX_SAFE_INTEGER]);

/** Local checkpoints are independent of upload success. No camera is opened on recovery. */
export function recordingBackup(name = 'osl-recordings-v1'): RecordingBackup {
	async function open(): Promise<IDBDatabase> {
		return new Promise((resolve, reject) => {
			if (typeof indexedDB === 'undefined') { reject(new Error('Local recording backup is unavailable.')); return; }
			const request = indexedDB.open(name, 1);
			let abandoned = false;
			const fail = (error: unknown) => {
				abandoned = true;
				clearTimeout(timer);
				reject(error);
			};
			// WebKit storage can stop responding after process/storage failures.
			// A backup must not indefinitely prevent saving the in-memory original.
			const timer = setTimeout(() => fail(new Error('Local recording backup timed out.')), 5000);
			request.onupgradeneeded = () => {
				request.result.createObjectStore('recordings', { keyPath: 'id' });
				request.result.createObjectStore('chunks');
			};
			request.onsuccess = () => {
				clearTimeout(timer);
				if (abandoned) request.result.close();
				else resolve(request.result);
			};
			request.onerror = () => fail(request.error);
			request.onblocked = () => fail(new Error('Local recording backup is blocked.'));
		});
	}
	async function write(action: (recordings: IDBObjectStore, chunks: IDBObjectStore) => void) {
		const db = await open();
		try {
			await new Promise<void>((resolve, reject) => {
				const tx = db.transaction(['recordings', 'chunks'], 'readwrite', { durability: 'strict' });
				const timer = setTimeout(() => tx.abort(), 10000);
				tx.oncomplete = () => { clearTimeout(timer); resolve(); };
				tx.onabort = () => { clearTimeout(timer); reject(tx.error || new Error('Could not back up recording.')); };
				action(tx.objectStore('recordings'), tx.objectStore('chunks'));
			});
		} finally { db.close(); }
	}
	return {
		append: (checkpoint, chunk, index) => write((recordings, chunks) => {
			recordings.put(checkpoint);
			chunks.put(chunk, [checkpoint.id, index]);
		}),
		put: (recording) => write((recordings, chunks) => {
			recordings.put(recording);
			chunks.delete(chunkRange(recording.id));
		}),
		remove: (id) => write((recordings, chunks) => {
			recordings.delete(id);
			chunks.delete(chunkRange(id));
		}),
		async list() {
			const db = await open();
			try {
				return await new Promise<Recording[]>((resolve, reject) => {
					const tx = db.transaction(['recordings', 'chunks'], 'readonly');
					const result: Recording[] = [];
					const timer = setTimeout(() => tx.abort(), 10000);
					tx.oncomplete = () => { clearTimeout(timer); resolve(result.sort((a, b) => a.startedAt.localeCompare(b.startedAt))); };
					tx.onabort = () => { clearTimeout(timer); reject(tx.error); };
					const request = tx.objectStore('recordings').getAll();
					request.onsuccess = () => {
						for (const row of request.result as (Recording & CaptureCheckpoint)[]) {
							if (row.file) {
								result.push({ ...row, file: recordingFile([row.file], row.mode, row.startedAt, row.file.type) });
								continue;
							}
							const chunks = tx.objectStore('chunks').getAll(chunkRange(row.id));
							chunks.onsuccess = () => {
								if (chunks.result.length) result.push({ ...row, interrupted: true,
									file: recordingFile(chunks.result, row.mode, row.startedAt, row.mime) });
							};
						}
					};
				});
			} finally { db.close(); }
		}
	};
}
