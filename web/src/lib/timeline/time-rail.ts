import { buildTimeTicks, HEADER_HEIGHT, type TimelineCanvasLayout } from './geometry';
import { VERTICAL_OVERSCAN } from './viewport';

export class TimeRail {
	private railKey = '';
	private railZoom = 0;
	private railOriginMs = 0;
	private tickNodes = new Map<number, { tickEl: HTMLElement; lineEl: HTMLElement }>();
	clear() {
		this.tickNodes.clear();
		this.railKey = '';
	}
	render(canvas: TimelineCanvasLayout, coordShift: number, virtualScrollTop: number, viewportHeight: number,
		timeRailEl: HTMLElement, hourLinesEl: HTMLElement, virtualYToMs: (y: number) => number) {
		if (this.railZoom !== canvas.zoom || this.railOriginMs !== canvas.startMs) {
			for (const pair of this.tickNodes.values()) {
				pair.tickEl.remove();
				pair.lineEl.remove();
			}
			this.tickNodes.clear();
			this.railKey = '';
			this.railZoom = canvas.zoom;
			this.railOriginMs = canvas.startMs;
		}

		const vh = viewportHeight || 760;
		const topVirtualY = Math.max(HEADER_HEIGHT, virtualScrollTop - VERTICAL_OVERSCAN);
		const bottomVirtualY = Math.min(canvas.virtualHeight, virtualScrollTop + vh + VERTICAL_OVERSCAN);
		const tickStartMs = Math.max(canvas.startMs, virtualYToMs(topVirtualY));
		const tickEndMs = Math.min(canvas.endMs, virtualYToMs(bottomVirtualY));

		const ticks = buildTimeTicks(tickStartMs, tickEndMs, canvas.zoom, undefined, canvas.startMs);
		const maxTickDomY = canvas.domHeight - 12;
		const visibleTicks = ticks.filter((tick) => {
			const domY = tick.y - coordShift;
			return domY >= HEADER_HEIGHT && domY <= maxTickDomY;
		});

		const firstMs = visibleTicks.length ? visibleTicks[0].timeMs : 0;
		const lastMs = visibleTicks.length ? visibleTicks[visibleTicks.length - 1].timeMs : 0;
		const shiftKey = canvas.compressed ? Math.round(coordShift) : 0;
		const key = `${canvas.startMs}:${canvas.zoom}:${visibleTicks.length}:${firstMs}:${lastMs}:${shiftKey}`;
		if (this.railKey === key) return;
		this.railKey = key;

		const nextKeys = new Set<number>();
		for (const tick of visibleTicks) nextKeys.add(tick.timeMs);

		for (const [timeMs, pair] of this.tickNodes) {
			if (!nextKeys.has(timeMs)) {
				pair.tickEl.remove();
				pair.lineEl.remove();
				this.tickNodes.delete(timeMs);
			}
		}

		const tickFrag = document.createDocumentFragment();
		const lineFrag = document.createDocumentFragment();
		for (const tick of visibleTicks) {
			const domY = tick.y - coordShift;
			const isHour = new Date(tick.timeMs).getMinutes() === 0;
			const existing = this.tickNodes.get(tick.timeMs);
			if (existing) {
				if (canvas.compressed) {
					existing.tickEl.style.top = `${domY + (isHour ? 16 : 0)}px`;
					existing.lineEl.style.top = `${domY + (isHour ? 4 : 0)}px`;
				}
				continue;
			}
			const tickEl = document.createElement('time');
			tickEl.dateTime = new Date(tick.timeMs).toISOString();
			tickEl.className = `osl-tl-tick${tick.isMajor ? ' is-major' : ''}${isHour ? ' is-hour' : ''}`;
			tickEl.style.top = `${domY + (isHour ? 16 : 0)}px`;
			tickEl.textContent = tick.label;
			if (tick.dayBoundary) {
				tickEl.title = tick.dayBoundary;
				tickEl.setAttribute('aria-label', tick.dayBoundary);
			}
			tickFrag.append(tickEl);

			const lineEl = document.createElement('div');
			lineEl.className = `osl-tl-line${isHour ? ' is-hour' : ''}${tick.dayBoundary ? ' is-day' : ''}`;
			lineEl.style.top = `${domY + (isHour ? 4 : 0)}px`;
			lineEl.style.height = `${Math.max(0, 60 * canvas.zoom - 8)}px`;
			lineFrag.append(lineEl);

			this.tickNodes.set(tick.timeMs, { tickEl, lineEl });
		}
		if (tickFrag.childNodes.length) timeRailEl.append(tickFrag);
		if (lineFrag.childNodes.length) hourLinesEl.append(lineFrag);
	}

}
