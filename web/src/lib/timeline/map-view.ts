import type * as LeafletTypes from 'leaflet';
import type { TimelineRecord } from '../api/types';
import { mapTileUrl, mapTileOptions } from '../registry/map-tiles';

export interface MapPoint {
	lat: number;
	lon: number;
	accuracy?: number;
	label: string;
	timeMs: number;
	kind?: 'station';
}

export interface TimelineMapViewOptions {
	viewport: HTMLElement;
	onSelectRecord: (record: TimelineRecord) => void;
}

interface MapNode {
	key: string;
	record: TimelineRecord;
	points: MapPoint[];
	approximate?: boolean;
	signature: string;
	element: HTMLElement;
	canvas: HTMLElement;
	status: HTMLElement;
	caption: HTMLElement;
	map?: LeafletTypes.Map;
	tileLayer?: LeafletTypes.TileLayer;
	resizeObserver?: ResizeObserver;
	visible: boolean;
	busy: boolean;
	autoFit: boolean;
	fitting: boolean;
	width: number;
	height: number;
	generation: number;
	failedTiles: number;
}

let routeCounter = 0;

function routeOpacity(points: MapPoint[], index: number): number {
	const span = points[points.length - 1].timeMs - points[0].timeMs;
	const ratio =
		span > 0
			? (points[index].timeMs - points[0].timeMs) / span
			: index / Math.max(1, points.length - 1);
	return 0.2 + 0.8 * Math.max(0, Math.min(1, ratio));
}

function clampLat(lat: number): number {
	return Math.max(-85.05112878, Math.min(85.05112878, lat));
}

function coordinateFallback(points: MapPoint[]): string {
	const last = points[points.length - 1];
	return [
		points.length > 1 ? `${points.length} samples` : '',
		last ? `${last.lat.toFixed(4)}, ${last.lon.toFixed(4)}` : ''
	]
		.filter(Boolean)
		.join(' · ');
}

function captionText(points: MapPoint[], approximate?: boolean): string {
	const last = points[points.length - 1];
	if (!last) return '';
	if (points.every(point => point.kind === 'station')) {
		return points.length > 1
			? `${points.length} stations · Entry sequence`
			: last.label;
	}
	const acc = last.accuracy !== undefined ? `±${Math.round(last.accuracy)} m` : '';
	return [
		points.length > 1 ? `${points.length} samples · ${last.label}` : last.label,
		acc,
		approximate ? 'Rounded location' : ''
	]
		.filter(Boolean)
		.join(' · ');
}

/**
 * Live interactive Leaflet map preview cards for Timeline location columns/records.
 * Mirrors Open Source Life's TimelineMapView: lazy tile loading on intersection, pan/zoom/recenter
 * controls, wheel pass-through to timeline scroll/zoom, accuracy circles, and route lines.
 */
export class TimelineMapView {
	private nodes = new Map<string, MapNode>();
	private observer: IntersectionObserver | null = null;
	private leafletPromise: Promise<typeof LeafletTypes> | null = null;
	private closed = false;
	private options: TimelineMapViewOptions;

	constructor(options: TimelineMapViewOptions) {
		this.options = options;
		if (typeof IntersectionObserver !== 'undefined') {
			this.observer = new IntersectionObserver(
				(entries) => {
					for (const item of entries) {
						const key = (item.target as HTMLElement).dataset.mapKey;
						const node = key ? this.nodes.get(key) : undefined;
						if (!node) continue;
						node.visible = item.isIntersecting;
						if (node.visible) {
							void this.ensureMap(node);
						}
					}
				},
				{ root: options.viewport, rootMargin: '120px' }
			);
		}
	}

	getOrCreate(
		key: string,
		record: TimelineRecord,
		points: MapPoint[],
		widthPx: number,
		heightPx: number,
		approximate?: boolean
	): HTMLElement {
		const signature = JSON.stringify(points);
		let node = this.nodes.get(key);
		if (node && node.signature !== signature) {
			// Leave the old element mounted so its owner can replace it in place.
			this.releaseNode(node);
			this.nodes.delete(key);
			node = undefined;
		}
		if (!node) {
			node = this.createNode(key, record, points, signature, approximate);
			this.nodes.set(key, node);
		} else {
			node.record = record;
			node.points = points;
			node.approximate = approximate;
		}

		node.element.classList.toggle('is-strip', heightPx < 80);
		node.caption.textContent = captionText(points, approximate);
		if (node.map) {
			this.resizeNode(node);
		}
		if (this.observer) {
			this.observer.observe(node.element);
		} else if (widthPx > 0 && heightPx > 0) {
			node.visible = true;
			void this.ensureMap(node);
		}
		return node.element;
	}

	updateSize(key: string, heightPx: number) {
		const node = this.nodes.get(key);
		if (!node) return;
		node.element.classList.toggle('is-strip', heightPx < 80);
		if (node.map) this.resizeNode(node);
	}

	releaseDetached() {
		for (const [key, node] of this.nodes) {
			if (!node.element.isConnected) {
				this.releaseNode(node);
				this.nodes.delete(key);
			}
		}
	}

	destroy() {
		this.closed = true;
		this.observer?.disconnect();
		this.observer = null;
		for (const node of this.nodes.values()) {
			this.releaseNode(node);
			node.element.remove();
		}
		this.nodes.clear();
	}

	private loadLeaflet(): Promise<typeof LeafletTypes> {
		if (!this.leafletPromise) {
			this.leafletPromise = import('leaflet').then((mod) => (mod.default || mod) as typeof LeafletTypes);
		}
		return this.leafletPromise;
	}

	private createNode(
		key: string,
		record: TimelineRecord,
		points: MapPoint[],
		signature: string,
		approximate?: boolean
	): MapNode {
		const element = document.createElement('div');
		element.className = 'osl-tl-card osl-tl-map-card is-loading';
		element.dataset.recordId = record.id;
		element.dataset.mapKey = key;
		element.setAttribute('role', 'group');
		element.setAttribute('aria-label', `Map: ${points[points.length - 1]?.label || 'Saved location'}`);

		const canvas = document.createElement('div');
		canvas.className = 'osl-tl-map-canvas';
		canvas.setAttribute('aria-label', 'Location map');
		canvas.setAttribute('aria-busy', 'true');

		const status = document.createElement('div');
		status.className = 'osl-tl-map-status';

		const caption = document.createElement('div');
		caption.className = 'osl-tl-map-caption';
		caption.textContent = captionText(points, approximate);

		const controls = document.createElement('div');
		controls.className = 'osl-tl-map-controls';

		const node: MapNode = {
			key,
			record,
			points,
			approximate,
			signature,
			element,
			canvas,
			status,
			caption,
			visible: !this.observer,
			busy: false,
			autoFit: true,
			fitting: false,
			width: 0,
			height: 0,
			generation: 0,
			failedTiles: 0
		};

		const actions: Array<[string, string, () => void]> = [
			['−', 'Zoom map out', () => node.map?.zoomOut()],
			['+', 'Zoom map in', () => node.map?.zoomIn()],
			['⌖', 'Recenter map', () => this.centerNode(node)],
			['↗', 'Record details', () => this.options.onSelectRecord(node.record)]
		];
		for (const [text, label, fn] of actions) {
			const btn = document.createElement('button');
			btn.type = 'button';
			btn.textContent = text;
			btn.setAttribute('aria-label', label);
			btn.title = label;
			btn.addEventListener('click', (e) => {
				e.stopPropagation();
				fn();
			});
			controls.append(btn);
		}

		const retry = document.createElement('button');
		retry.type = 'button';
		retry.className = 'osl-tl-map-retry';
		retry.textContent = 'Retry';
		retry.addEventListener('click', (e) => {
			e.stopPropagation();
			element.classList.remove('has-error');
			element.classList.add('is-loading');
			canvas.setAttribute('aria-busy', 'true');
			status.textContent = '';
			node.failedTiles = 0;
			if (node.tileLayer) {
				node.tileLayer.redraw();
			} else {
				void this.ensureMap(node);
			}
		});

		element.append(canvas, status, caption, controls, retry);

		if (typeof ResizeObserver !== 'undefined') {
			node.resizeObserver = new ResizeObserver(() => this.resizeNode(node));
			node.resizeObserver.observe(canvas);
		}

		// Forward wheel gestures to Timeline so scrolling/pinching never traps on map cards
		canvas.addEventListener(
			'wheel',
			(e) => {
				if (e.ctrlKey || e.metaKey) {
					e.preventDefault();
					e.stopPropagation();
					this.options.viewport.dispatchEvent(
						new WheelEvent('wheel', {
							bubbles: true,
							cancelable: true,
							ctrlKey: e.ctrlKey,
							metaKey: e.metaKey,
							shiftKey: e.shiftKey,
							deltaX: e.deltaX,
							deltaY: e.deltaY,
							deltaMode: e.deltaMode,
							clientX: e.clientX,
							clientY: e.clientY
						})
					);
				} else {
					e.stopImmediatePropagation();
				}
			},
			{ capture: true, passive: false }
		);

		return node;
	}

	private async ensureMap(node: MapNode) {
		if (this.closed || !node.visible || node.busy || node.map) return;
		if (!node.canvas.clientWidth || !node.canvas.clientHeight) return;
		if (typeof navigator !== 'undefined' && navigator.onLine === false) {
			node.element.classList.remove('is-loading');
			node.element.classList.add('has-error');
			node.canvas.setAttribute('aria-busy', 'false');
			node.status.textContent = `Map unavailable · ${coordinateFallback(node.points)}`;
			return;
		}

		node.busy = true;
		const generation = node.generation;
		try {
			const L = await this.loadLeaflet();
			if (this.closed || generation !== node.generation || !node.element.isConnected) return;
			if (!node.canvas.clientWidth || !node.canvas.clientHeight) return;

			const map = L.map(node.canvas, {
				zoomControl: false,
				attributionControl: true,
				scrollWheelZoom: false,
				doubleClickZoom: false,
				touchZoom: false,
				boxZoom: false,
				keyboard: true,
				trackResize: false,
				zoomAnimation: false,
				fadeAnimation: false,
				markerZoomAnimation: false,
				minZoom: 1,
				maxZoom: 18
			});
			map.attributionControl.setPrefix(false);
			map.on('movestart zoomstart', () => {
				if (!node.fitting) node.autoFit = false;
			});

			node.map = map;
			this.centerNodeWithLeaflet(node, L);
			this.drawRoute(node, L);

			const pts = node.points;
			for (let i = 0; i < pts.length; i++) {
				if (pts.length > 2 && i !== 0 && i !== pts.length - 1 && pts[i].kind !== 'station') continue;
				const pt = pts[i];
				const lat = clampLat(pt.lat);
				const isStart = pts.length > 1 && i === 0;
				const isEnd = pts.length > 1 && i === pts.length - 1;
				const marker = L.marker([lat, pt.lon], {
					icon: L.divIcon({
						className: `osl-tl-map-pin${isStart ? ' is-start' : isEnd ? ' is-end' : ''}`,
						html: '<span></span>',
						iconSize: [14, 14],
						iconAnchor: [7, 7]
					}),
					keyboard: false
				}).addTo(map);
				const label = document.createElement('span');
				label.textContent = `${pt.label} · ${new Date(pt.timeMs).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`;
				marker.bindTooltip(label);
				if (pt.accuracy && pt.accuracy > 0 && L.Browser.svg) {
					L.circle([lat, pt.lon], {
						radius: pt.accuracy,
						color: 'var(--accent)',
						weight: 1,
						fillOpacity: 0.12,
						interactive: false
					}).addTo(map);
				}
			}

			const tileLayer = L.tileLayer(mapTileUrl, {
				...mapTileOptions,
				noWrap: true,
				keepBuffer: 0,
				updateWhenIdle: true
			});
			tileLayer.on('loading', () => {
				node.failedTiles = 0;
				node.element.classList.add('is-loading');
				node.canvas.setAttribute('aria-busy', 'true');
			});
			tileLayer.on('load', () => {
				if (generation !== node.generation) return;
				if (!node.failedTiles) {
					node.status.textContent = '';
					node.element.classList.remove('has-error', 'is-loading');
					node.canvas.setAttribute('aria-busy', 'false');
				}
			});
			tileLayer.on('tileerror', () => {
				if (generation !== node.generation) return;
				node.failedTiles++;
				node.element.classList.remove('is-loading');
				node.element.classList.add('has-error');
				node.canvas.setAttribute('aria-busy', 'false');
				node.status.textContent = `Map unavailable · ${coordinateFallback(node.points)}`;
			});
			tileLayer.addTo(map);
			node.tileLayer = tileLayer;
		} catch {
			if (generation !== node.generation) return;
			try {
				node.map?.remove();
			} catch {
				// ignore
			}
			node.map = undefined;
			node.element.classList.remove('is-loading');
			node.element.classList.add('has-error');
			node.canvas.setAttribute('aria-busy', 'false');
			node.status.textContent = `Map unavailable · ${coordinateFallback(node.points)}`;
		} finally {
			node.busy = false;
		}
	}

	private drawRoute(node: MapNode, L: typeof LeafletTypes) {
		const points = node.points;
		if (points.length < 2 || !node.map) return;
		const map = node.map;
		const ns = 'http://www.w3.org/2000/svg';
		const svg = document.createElementNS(ns, 'svg');
		svg.classList.add('osl-tl-map-route');
		svg.setAttribute('aria-hidden', 'true');
		const defs = document.createElementNS(ns, 'defs');
		svg.append(defs);

		const indices =
			points.length <= 256
				? points.map((_, i) => i)
				: Array.from({ length: 256 }, (_, i) => Math.round((i * (points.length - 1)) / 255));

		const segments = indices.slice(1).map((index, j) => {
			const previous = indices[j];
			const id = `osl-route-${++routeCounter}`;
			const gradient = document.createElementNS(ns, 'linearGradient');
			gradient.id = id;
			gradient.setAttribute('gradientUnits', 'userSpaceOnUse');
			for (const [offset, at] of [
				['0%', previous],
				['100%', index]
			] as Array<[string, number]>) {
				const stop = document.createElementNS(ns, 'stop');
				stop.setAttribute('offset', offset);
				stop.setAttribute('stop-color', 'var(--accent)');
				stop.setAttribute('stop-opacity', String(routeOpacity(points, at)));
				gradient.append(stop);
			}
			defs.append(gradient);
			const line = document.createElementNS(ns, 'line');
			line.setAttribute('stroke', `url(#${id})`);
			line.setAttribute('stroke-width', '3');
			line.setAttribute('stroke-linecap', 'round');
			if (points[previous].kind === 'station' && points[index].kind === 'station') {
				line.setAttribute('stroke-dasharray', '6 5');
			}
			svg.append(line);
			return { previous, index, gradient, line };
		});

		map.getPanes().overlayPane.append(svg);

		const redraw = () => {
			const size = map.getSize();
			svg.setAttribute('width', String(size.x));
			svg.setAttribute('height', String(size.y));
			L.DomUtil.setPosition(svg as unknown as HTMLElement, map.containerPointToLayerPoint([0, 0]));
			for (const { previous, index, gradient, line } of segments) {
				const a = points[previous];
				const b = points[index];
				const start = map.latLngToContainerPoint([clampLat(a.lat), a.lon]);
				const finish = map.latLngToContainerPoint([clampLat(b.lat), b.lon]);
				line.style.display = Math.abs(a.lon - b.lon) > 180 ? 'none' : '';
				for (const el of [gradient, line]) {
					el.setAttribute('x1', String(start.x));
					el.setAttribute('y1', String(start.y));
					el.setAttribute('x2', String(finish.x));
					el.setAttribute('y2', String(finish.y));
				}
			}
		};

		map.on('move zoomend resize viewreset', redraw);
		redraw();
	}

	private resizeNode(node: MapNode) {
		if (this.closed) return;
		if (!node.map) {
			if (node.visible) void this.ensureMap(node);
			return;
		}
		const width = node.canvas.clientWidth;
		const height = node.canvas.clientHeight;
		if (!width || !height || (width === node.width && height === node.height)) return;
		node.width = width;
		node.height = height;
		node.map.invalidateSize({ pan: true, animate: false });
		if (node.autoFit) this.centerNode(node);
	}

	private centerNode(node: MapNode) {
		if (!node.map || !this.leafletPromise) return;
		void this.leafletPromise.then((L) => {
			if (!this.closed && node.map) this.centerNodeWithLeaflet(node, L);
		});
	}

	private centerNodeWithLeaflet(node: MapNode, L: typeof LeafletTypes) {
		if (!node.map || node.points.length === 0) return;
		const width = node.canvas.clientWidth;
		const height = node.canvas.clientHeight;
		if (!width || !height) return;
		node.autoFit = true;
		node.fitting = true;
		node.width = width;
		node.height = height;
		try {
			node.map.invalidateSize({ pan: true, animate: false });
			const bounds = L.latLngBounds([]);
			for (const pt of node.points) {
				const ll = L.latLng(clampLat(pt.lat), pt.lon);
				bounds.extend(pt.accuracy && pt.accuracy > 0 ? ll.toBounds(pt.accuracy * 2) : ll);
			}
			const padX = Math.min(16, width / 8);
			node.map.fitBounds(bounds, {
				paddingTopLeft: [padX, Math.min(16, height / 6)],
				paddingBottomRight: [padX, Math.min(height / 3, height >= 80 ? 32 : 12)],
				maxZoom: 14,
				animate: false
			});
		} finally {
			node.fitting = false;
		}
	}

	private releaseNode(node: MapNode) {
		node.generation++;
		this.observer?.unobserve(node.element);
		node.resizeObserver?.disconnect();
		node.resizeObserver = undefined;
		const map = node.map;
		node.map = undefined;
		node.tileLayer = undefined;
		try {
			map?.remove();
		} catch {
			// ignore
		}
	}
}
