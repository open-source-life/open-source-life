<script lang="ts">
	import { onMount } from 'svelte';
	import { dev } from '$app/environment';
	import { appStore } from '$lib/state/store.svelte';
	import 'leaflet/dist/leaflet.css';
	import '../app.scss';

	let { children } = $props();

	onMount(() => {
		if (dev || !window.isSecureContext || !('serviceWorker' in navigator) || appStore.api.isDesktopApp()) return;
		void navigator.serviceWorker.register('/service-worker.js', { updateViaCache: 'none' })
			.catch((error) => console.warn('Unable to register offline support', error));
	});
</script>

{@render children()}
