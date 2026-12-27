<script lang="ts">
	import { onMount } from 'svelte';
	import type * as LeafletTypes from 'leaflet';
	import { appStore } from '../state/store.svelte';
	import CopyChip from './CopyChip.svelte';
	import Icon from './Icon.svelte';
	import { mapTileUrl, mapTileOptions } from '../registry/map-tiles';

	interface Props {
		latitude: number;
		longitude: number;
		accuracy?: number;
		label?: string;
		offline?: boolean;
	}

	let { latitude, longitude, accuracy, label, offline = false }: Props = $props();

	let mapEl: HTMLDivElement | undefined = $state();
	let tileFailed = $state(false);
	let mapInstance: LeafletTypes.Map | null = null;

	let coordsText = $derived(`${latitude.toFixed(5)}, ${longitude.toFixed(5)}`);
	let mapsUrl = $derived(
		`https://www.openstreetmap.org/?mlat=${latitude.toFixed(6)}&mlon=${longitude.toFixed(6)}#map=15/${latitude.toFixed(6)}/${longitude.toFixed(6)}`
	);

	function openMaps(e: MouseEvent) {
		if (appStore.api.isDesktopApp()) {
			e.preventDefault();
			appStore.api.openExternal(mapsUrl);
		}
	}

	onMount(() => {
		if (!mapEl || offline) return;
		let disposed = false;
		let ro: ResizeObserver | null = null;

		import('leaflet').then((L) => {
			if (disposed || !mapEl) return;
			const map = L.map(mapEl, {
				center: [latitude, longitude],
				zoom: 14,
				zoomControl: true,
				attributionControl: true
			});
			map.attributionControl.setPrefix(false);
			mapInstance = map;

			if (typeof ResizeObserver !== 'undefined') {
				ro = new ResizeObserver(() => {
					mapInstance?.invalidateSize();
				});
				ro.observe(mapEl);
			}

			const tiles = L.tileLayer(mapTileUrl, mapTileOptions);
			tiles.on('tileerror', () => {
				tileFailed = true;
			});
			tiles.addTo(map);

			L.circleMarker([latitude, longitude], {
				radius: 7,
				color: 'var(--accent-fg)',
				weight: 2,
				fillColor: 'var(--accent)',
				fillOpacity: 0.95
			}).addTo(map);

			if (accuracy && accuracy > 0) {
				L.circle([latitude, longitude], {
					radius: accuracy,
					color: 'var(--accent)',
					weight: 1,
					fillOpacity: 0.14
				}).addTo(map);
			}
		}).catch(() => {
			if (!disposed) tileFailed = true;
		});

		return () => {
			disposed = true;
			ro?.disconnect();
			ro = null;
			mapInstance?.remove();
			mapInstance = null;
		};
	});
</script>

<div class="loc-card">
	{#if offline || tileFailed}
		<div class="loc-offline-visual" aria-label="Offline coordinate view">
			<svg viewBox="0 0 240 120" class="loc-grid">
				{#each [30, 60, 90] as y}
					<line x1="0" y1={y} x2="240" y2={y} stroke="var(--border-subtle)" />
				{/each}
				{#each [48, 96, 144, 192] as x}
					<line x1={x} y1="0" x2={x} y2="120" stroke="var(--border-subtle)" />
				{/each}
				<circle cx="120" cy="60" r="18" fill="var(--accent-soft)" stroke="var(--accent)" stroke-width="1" />
				<circle cx="120" cy="60" r="5" fill="var(--accent)" stroke="var(--bg-surface)" stroke-width="2" />
			</svg>
			<span class="loc-offline-tag">Map unavailable offline</span>
		</div>
	{:else}
		<div class="loc-map" bind:this={mapEl}></div>
	{/if}

	<div class="loc-meta tabular">
		{#if label}
			<span class="loc-label">
				<Icon name="map-pin" size={12} />
				<strong>{label}</strong>
			</span>
		{/if}
		<CopyChip
			text={coordsText}
			label={coordsText}
			title="Copy coordinates"
			successMessage="Copied coordinates"
			leadingIcon={!label ? 'map-pin' : undefined}
			class="loc-chip"
			surface="control"
			pill
		/>
		{#if accuracy !== undefined}
			<span class="pill" title="Location accuracy">±{Math.round(accuracy)} m</span>
		{/if}
		<a
			href={mapsUrl}
			target="_blank"
			rel="noopener noreferrer"
			class="loc-link"
			title="Open in OpenStreetMap"
			onclick={openMaps}
		>
			<span>Map</span>
			<Icon name="external" size={11} />
		</a>
	</div>
</div>

<style>
	.loc-card {
		border-radius: var(--radius-lg);
		overflow: hidden;
		background: var(--bg-surface);
	}
	.loc-map {
		width: 100%;
		height: clamp(180px, 30dvh, 260px);
		background: var(--bg-subtle);
	}
	.loc-map :global(.leaflet-bar) {
		border: 0;
		border-radius: var(--radius-pill);
		overflow: hidden;
		background: var(--bg-elevated);
		box-shadow: none;
	}
	.loc-map :global(.leaflet-bar a) {
		width: 40px;
		height: 40px;
		line-height: 40px;
		background: transparent;
		color: var(--text-secondary);
		transition: background 80ms ease, color 80ms ease;
	}
	.loc-map :global(.leaflet-bar a:first-child) {
		border-top-left-radius: var(--radius-pill);
		border-top-right-radius: var(--radius-pill);
	}
	.loc-map :global(.leaflet-bar a:last-child) {
		border-bottom-left-radius: var(--radius-pill);
		border-bottom-right-radius: var(--radius-pill);
	}
	.loc-map :global(.leaflet-bar a:focus-visible) {
		outline-offset: var(--focus-ring-inset-offset);
	}
	.loc-map :global(.leaflet-bar a:hover) {
		background: var(--state-hover, var(--bg-hover));
		color: var(--text-primary);
	}
	.loc-map :global(.leaflet-control-attribution) {
		border-radius: var(--radius-pill);
		padding: 3px 10px;
		font-size: 10px;
		background: color-mix(in srgb, var(--bg-elevated) 82%, transparent) !important;
		box-shadow: none;
	}
	.loc-offline-visual {
		position: relative;
		height: 140px;
		background: var(--bg-subtle);
		display: flex;
		align-items: center;
		justify-content: center;
	}
	.loc-grid {
		width: 100%;
		height: 100%;
	}
	.loc-offline-tag {
		position: absolute;
		bottom: 10px;
		right: 12px;
		font-size: 11px;
		padding: 4px 10px;
		border-radius: var(--radius-pill);
		background: var(--bg-elevated);
		color: var(--text-secondary);
	}
	.loc-meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
		padding: 12px 14px;
		font-size: 12.5px;
		background: var(--bg-subtle);
	}
	.loc-label {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		color: var(--text-primary);
		margin-right: 2px;
	}
	.loc-link {
		margin-left: auto;
		display: inline-flex;
		align-items: center;
		gap: 5px;
		min-height: 32px;
		padding: 4px 12px;
		border-radius: var(--radius-pill);
		font-size: 12px;
		font-weight: 500;
		color: var(--tonal-fg);
		background: var(--tonal-bg);
		text-decoration: none;
		transition: background 80ms ease;
	}
	.loc-link:hover {
		background: var(--tonal-bg-hover);
	}
</style>
