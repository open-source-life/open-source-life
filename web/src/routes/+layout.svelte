<script lang="ts">
	import { onMount } from 'svelte';
	import { dev } from '$app/environment';
	import { appStore } from '$lib/state/store.svelte';
	import 'leaflet/dist/leaflet.css';
	import '../app.scss';

	let { children } = $props();

	onMount(() => {
		const isAndroidShell = typeof navigator !== 'undefined' && navigator.userAgent.includes('open-source-life-android/');
		const isLoopback = window.location.hostname === '127.0.0.1' || window.location.hostname === 'localhost';
		if (dev || !window.isSecureContext || !('serviceWorker' in navigator) || appStore.api.isDesktopApp() || isAndroidShell || isLoopback) return;
		void navigator.serviceWorker.register('/service-worker.js', { updateViaCache: 'none' })
			.catch((error) => console.warn('Unable to register offline support', error));
	});
</script>

{@render children()}
