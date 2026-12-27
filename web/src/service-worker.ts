/// <reference lib="webworker" />

import { build, files, version } from '$service-worker';

const worker = self as unknown as ServiceWorkerGlobalScope;
const CACHE_PREFIX = 'open-source-life-static-';
const CACHE = `${CACHE_PREFIX}${version}`;
const ASSETS = new Set([...build, ...files]);
const OFFLINE = '/offline.html';

worker.addEventListener('install', (event) => {
	event.waitUntil(caches.open(CACHE).then((cache) => cache.addAll([...ASSETS])));
	// Let updates wait until existing app windows close; never interrupt an editor or recording.
});

worker.addEventListener('activate', (event) => {
	event.waitUntil((async () => {
		const keys = await caches.keys();
		await Promise.all(keys
			.filter((key) => key.startsWith(CACHE_PREFIX) && key !== CACHE)
			.map((key) => caches.delete(key)));
		await worker.clients.claim();
	})());
});

worker.addEventListener('fetch', (event) => {
	const { request } = event;
	const url = new URL(request.url);
	if (request.method !== 'GET' || url.origin !== worker.location.origin || request.headers.has('range')) return;

	// The app's routes are / and ISO-week pages (/{YYYY-wWW}/). Never cache HTML or substitute
	// an offline page for /auth, /api, media, downloads, or third-party requests.
	if (request.mode === 'navigate' && (url.pathname === '/' || /^\/\d{4}-w(?:0[1-9]|[1-4]\d|5[0-3])\/$/.test(url.pathname))) {
		event.respondWith(fetch(request).catch(async () => {
			const cache = await caches.open(CACHE);
			return (await cache.match(OFFLINE)) ?? Response.error();
		}));
		return;
	}

	// Only build-time static assets are eligible. No runtime data enters Cache Storage.
	if (ASSETS.has(url.pathname) && !url.search) {
		event.respondWith((async () => {
			const cache = await caches.open(CACHE);
			return (await cache.match(request)) ?? fetch(request);
		})());
	}
});
