// Native WebKit integration fixture. Synthetic inputs only; never opens devices.
import { QuickRecorder, type Recording, type RecordingMode } from '../src/lib/recording/recorder.svelte';

declare global {
	interface Window {
		webkit: { messageHandlers: { result: { postMessage: (value: unknown) => void } } };
		oslPrepareClose?: () => Promise<boolean>;
	}
}
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const nativeRequest = MediaRecorder.prototype.requestData;

async function run(name: string, mode: RecordingMode, duration: number, exit: 'stop' | 'race' | 'destroy' | 'close') {
	window.webkit.messageHandlers.result.postMessage({ log: `Starting ${name}` });
	const audio = new AudioContext();
	const destination = audio.createMediaStreamDestination();
	const tone = audio.createOscillator();
	tone.connect(destination);
	const silent = audio.createGain();
	silent.gain.value = 0;
	tone.connect(silent).connect(audio.destination);
	tone.start();
	await audio.resume();
	window.webkit.messageHandlers.result.postMessage({ log: `Audio context ${audio.state}` });
	const canvas = document.createElement('canvas');
	canvas.width = 320;
	canvas.height = 240;
	document.body.append(canvas);
	const context = canvas.getContext('2d')!;
	const stream = new MediaStream(destination.stream.getAudioTracks());
	if (mode === 'video') stream.addTrack(canvas.captureStream(30).getVideoTracks()[0]);
	Object.defineProperty(navigator.mediaDevices, 'getUserMedia', { configurable: true, value: async () => stream });
	let recording!: Recording;
	// This harness tests real encoding, not WebKit's app-container storage setup.
	// Durable storage and failed/retried uploads have separate integration tests.
	const backups = new Map<string, Recording>();
	const recorder = new QuickRecorder(async (value) => { recording = value; }, {
		append: async () => {},
		put: async (value) => { backups.set(value.id, value); },
		remove: async (id) => { backups.delete(id); },
		list: async () => [...backups.values()]
	});
	let start = performance.now();
	const draw = () => {
		const tail = performance.now() - start > duration - 400;
		context.fillStyle = tail ? '#ff0000' : '#0000ff';
		context.fillRect(0, 0, canvas.width, canvas.height);
		tone.frequency.value = tail ? 880 : 440;
	};
	const timer = setInterval(draw, 30);
	draw();
	let finish: Promise<void> | undefined;
	if (exit === 'race') {
		MediaRecorder.prototype.requestData = function () {
			nativeRequest.call(this);
			// Stop in the same JS turn as the encoder's asynchronous fetch.
			if (performance.now() - start >= duration) finish = recorder.stop();
		};
	}
	await recorder.start(mode);
	window.webkit.messageHandlers.result.postMessage({ log: `Capture ${recorder.state}, audio time ${audio.currentTime}` });
	recorder['media']?.addEventListener('dataavailable', (e) => window.webkit.messageHandlers.result.postMessage({ log: `Data ${e.data.size}` }));
	recorder['media']?.addEventListener('stop', () => window.webkit.messageHandlers.result.postMessage({ log: 'Native stop event' }));
	let starting = 0;
	while (recorder.state === 'requesting') {
		await wait(100);
		if (++starting % 10 === 0) window.webkit.messageHandlers.result.postMessage({ log: `Still starting: audio ${audio.currentTime}, state ${recorder['media']?.state}` });
		if (starting > 100) throw new Error('Capture start timed out');
	}
	if (recorder.state !== 'recording') throw new Error(recorder.error);
	start = performance.now();
	await wait(duration);
	window.webkit.messageHandlers.result.postMessage({ log: `Stopping ${name}, ${recorder.state}` });
	if (exit === 'race') {
		while (!finish) await wait(5);
		await finish;
	} else if (exit === 'destroy') {
		await recorder.destroy();
	} else if (exit === 'close') {
		window.oslPrepareClose = () => recorder.prepareToClose();
		// The native runner calls the actual close bridge and waits for its promise.
		window.webkit.messageHandlers.result.postMessage({ close: true });
		while (!recording) await wait(5);
		await recorder.stop();
	} else {
		await recorder.stop();
	}
	clearInterval(timer);
	await audio.close();
	canvas.remove();
	MediaRecorder.prototype.requestData = nativeRequest;
	if (!recording || recorder.pending) throw new Error(recorder.error || 'No saved recording');
	const data = await new Promise<string>((resolve) => {
		const reader = new FileReader();
		reader.onload = () => {
			const url = reader.result as string;
			resolve(url.slice(url.indexOf(';base64,') + 8));
		};
		reader.readAsDataURL(recording.file);
	});
	window.webkit.messageHandlers.result.postMessage({ name, mode, expectedMs: duration,
		durationMs: recording.durationMs, type: recording.file.type, data });
	await recorder.destroy();
}

async function main() {
	try {
		// Exercise rapid restart and both supported containers on the actual engine.
		await run('video-short', 'video', 350, 'stop');
		await run('video-tail', 'video', 2350, 'stop');
		await run('video-long', 'video', 15050, 'stop');
		await run('video-fetch-race', 'video', 1800, 'race');
		await run('video-destroy', 'video', 2350, 'destroy');
		await run('video-native-close', 'video', 2350, 'close');
		await run('audio-fetch-race', 'audio', 1800, 'race');
		// Force MP4 using the real API's supported formats, not a mocked encoder.
		const supported = MediaRecorder.isTypeSupported.bind(MediaRecorder);
		MediaRecorder.isTypeSupported = (type) => type.includes('mp4') && supported(type);
		await run('mp4-fetch-race', 'video', 1800, 'race');
		window.webkit.messageHandlers.result.postMessage({ done: true });
	} catch (error) {
		window.webkit.messageHandlers.result.postMessage({ error: String(error) });
	} finally {
		MediaRecorder.prototype.requestData = nativeRequest;
	}
}

// Start after load, like the application's onMount.
window.addEventListener('load', () => { void main(); }, { once: true });
