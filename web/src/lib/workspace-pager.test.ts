// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { attachWorkspacePager, canAncestorScrollHorizontally, type WorkspacePagerState } from './workspace-pager';

function makeTouch(target: EventTarget, clientX: number, clientY: number, identifier = 1): Touch {
	return { identifier, target, clientX, clientY, pageX: clientX, pageY: clientY, screenX: clientX, screenY: clientY, radiusX: 1, radiusY: 1, rotationAngle: 0, force: 1 } as Touch;
}

function dispatchTouch(target: EventTarget, type: 'touchstart' | 'touchmove' | 'touchend' | 'touchcancel', touches: Touch[], changedTouches: Touch[] = touches) {
	const ev = new Event(type, { bubbles: true, cancelable: true }) as unknown as TouchEvent;
	Object.defineProperty(ev, 'touches', { value: touches });
	Object.defineProperty(ev, 'changedTouches', { value: changedTouches });
	Object.defineProperty(ev, 'targetTouches', { value: touches });
	target.dispatchEvent(ev);
	return ev;
}

function setMetrics(el: HTMLElement, metrics: { clientWidth: number; scrollWidth?: number; scrollLeft?: number }) {
	Object.defineProperty(el, 'clientWidth', { configurable: true, value: metrics.clientWidth });
	Object.defineProperty(el, 'scrollWidth', { configurable: true, value: metrics.scrollWidth ?? metrics.clientWidth });
	if (metrics.scrollLeft !== undefined) {
		Object.defineProperty(el, 'scrollLeft', { configurable: true, writable: true, value: metrics.scrollLeft });
	}
}

describe('workspace pager gestures', () => {
	let cleanup: (() => void) | undefined;

	afterEach(() => {
		cleanup?.();
		cleanup = undefined;
		document.body.innerHTML = '';
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	function mountPager(initialIndex = 1, width = 390, opts: { disabled?: boolean; canDeferEdgeRight?: () => boolean } = {}) {
		const viewport = document.createElement('div');
		setMetrics(viewport, { clientWidth: width });
		document.body.append(viewport);
		Object.defineProperty(window, 'innerWidth', { configurable: true, value: width });

		let index = initialIndex;
		let isDisabled = opts.disabled ?? false;
		const states: WorkspacePagerState[] = [];
		const prepared: number[] = [];
		const selected: number[] = [];

		cleanup = attachWorkspacePager(viewport, {
			getIndex: () => index,
			getCount: () => 3,
			isDisabled: () => isDisabled,
			canDeferEdgeRight: opts.canDeferEdgeRight,
			onState: (state) => states.push(state),
			onPrepareIndex: (i) => prepared.push(i),
			onSelectIndex: (i) => {
				selected.push(i);
				index = i;
			}
		});

		return {
			viewport,
			getIndex: () => index,
			setIndex: (i: number) => { index = i; },
			setDisabled: (v: boolean) => { isDisabled = v; },
			states,
			prepared,
			selected
		};
	}

	it('switches timeline -> main via touch swipe on mobile and wide touch tablets ONLY after finger up', () => {
		for (const width of [390, 1280]) {
			const ctx = mountPager(1, width);
			const card = document.createElement('button');
			ctx.viewport.append(card);

			dispatchTouch(card, 'touchstart', [makeTouch(card, 80, 400)]);
			const move1 = dispatchTouch(card, 'touchmove', [makeTouch(card, 110, 408)]);
			expect(move1.defaultPrevented).toBe(true);
			expect(ctx.prepared).toContain(0);
			dispatchTouch(card, 'touchmove', [makeTouch(card, 80 + width * 0.45, 415)]);
			// Must NOT switch while finger is still down!
			expect(ctx.selected).toEqual([]);
			expect(ctx.states.at(-1)?.dragging).toBe(true);

			dispatchTouch(card, 'touchend', [], [makeTouch(card, 80 + width * 0.45, 415)]);
			expect(ctx.selected).toEqual([0]);
			expect(ctx.getIndex()).toBe(0);
			cleanup?.();
			cleanup = undefined;
		}
	});

	it('cancels touch swipe cleanly if finger drags past threshold then returns before finger up', () => {
		const ctx = mountPager(1, 390);
		dispatchTouch(ctx.viewport, 'touchstart', [makeTouch(ctx.viewport, 80, 400)]);
		dispatchTouch(ctx.viewport, 'touchmove', [makeTouch(ctx.viewport, 260, 400)]);
		expect(ctx.selected).toEqual([]);
		dispatchTouch(ctx.viewport, 'touchmove', [makeTouch(ctx.viewport, 100, 400)]);
		dispatchTouch(ctx.viewport, 'touchend', [], [makeTouch(ctx.viewport, 100, 400)]);
		expect(ctx.selected).toEqual([]);
	});

	it('ignores vertical touch scrolling without calling preventDefault', () => {
		const ctx = mountPager(1, 390);
		const child = document.createElement('div');
		ctx.viewport.append(child);

		dispatchTouch(child, 'touchstart', [makeTouch(child, 150, 400)]);
		const move = dispatchTouch(child, 'touchmove', [makeTouch(child, 154, 440)]);
		expect(move.defaultPrevented).toBe(false);
		dispatchTouch(child, 'touchend', [], [makeTouch(child, 154, 440)]);

		expect(ctx.selected).toEqual([]);
		expect(ctx.states).toEqual([]);
	});

	it('cancels single-finger swipe cleanly when a second touch (pinch) starts', () => {
		const ctx = mountPager(1, 390);
		dispatchTouch(ctx.viewport, 'touchstart', [makeTouch(ctx.viewport, 80, 400, 1)]);
		dispatchTouch(ctx.viewport, 'touchmove', [makeTouch(ctx.viewport, 140, 400, 1)]);
		expect(ctx.states.at(-1)?.dragging).toBe(true);

		dispatchTouch(ctx.viewport, 'touchstart', [makeTouch(ctx.viewport, 140, 400, 1), makeTouch(ctx.viewport, 240, 400, 2)]);
		expect(ctx.states.at(-1)).toEqual({ dragging: false, dragX: 0, dragWidth: 0 });
		expect(ctx.selected).toEqual([]);
	});

	it('lets scrollable Columns grid pan horizontally, then switches columns -> timeline at left edge', () => {
		const ctx = mountPager(2, 390);
		const columnsViewport = document.createElement('div');
		columnsViewport.style.overflowX = 'auto';
		setMetrics(columnsViewport, { clientWidth: 390, scrollWidth: 1200, scrollLeft: 100 });
		ctx.viewport.append(columnsViewport);

		expect(canAncestorScrollHorizontally(columnsViewport, ctx.viewport, -20)).toBe(true);
		expect(canAncestorScrollHorizontally(columnsViewport, ctx.viewport, 20)).toBe(true);

		dispatchTouch(columnsViewport, 'touchstart', [makeTouch(columnsViewport, 80, 400)]);
		const scrollMove = dispatchTouch(columnsViewport, 'touchmove', [makeTouch(columnsViewport, 220, 400)]);
		expect(scrollMove.defaultPrevented).toBe(false);
		dispatchTouch(columnsViewport, 'touchend', [], [makeTouch(columnsViewport, 220, 400)]);
		expect(ctx.selected).toEqual([]);

		columnsViewport.scrollLeft = 0;
		dispatchTouch(columnsViewport, 'touchstart', [makeTouch(columnsViewport, 80, 400)]);
		const switchMove = dispatchTouch(columnsViewport, 'touchmove', [makeTouch(columnsViewport, 220, 400)]);
		expect(switchMove.defaultPrevented).toBe(true);
		expect(ctx.selected).toEqual([]);
		dispatchTouch(columnsViewport, 'touchend', [], [makeTouch(columnsViewport, 220, 400)]);
		expect(ctx.selected).toEqual([1]);
	});

	it('tracks macOS trackpad horizontal wheel live and commits ONLY upon release (never mid-swipe)', () => {
		vi.useFakeTimers();
		let now = 1000;
		vi.spyOn(performance, 'now').mockImplementation(() => now);

		const ctx = mountPager(2, 1360);
		const child = document.createElement('div');
		ctx.viewport.append(child);

		// Swipe right past threshold: must stay in dragging state until fingers lift!
		for (const deltaX of [-60, -70, -70]) {
			now += 16;
			const ev = new WheelEvent('wheel', { deltaX, deltaY: 0, bubbles: true, cancelable: true });
			child.dispatchEvent(ev);
			expect(ev.defaultPrevented).toBe(true);
		}
		expect(ctx.selected).toEqual([]);
		expect(ctx.states.at(-1)?.dragging).toBe(true);

		// Release (idle timer fires) -> commits exactly one step: columns -> timeline.
		now += 130;
		vi.advanceTimersByTime(130);
		expect(ctx.selected).toEqual([1]);

		// Stray inertia tail right after commit must be absorbed, never double-jumping to Main.
		for (const deltaX of [-45, -35, -25]) {
			now += 20;
			const ev = new WheelEvent('wheel', { deltaX, deltaY: 0, bubbles: true, cancelable: true });
			child.dispatchEvent(ev);
			expect(ev.defaultPrevented).toBe(true);
		}
		now += 150;
		vi.advanceTimersByTime(150);
		expect(ctx.selected).toEqual([1]);

		// Fresh swipe after pause -> switches timeline -> main on release.
		now += 250;
		for (const deltaX of [-60, -60, -60]) {
			now += 16;
			child.dispatchEvent(new WheelEvent('wheel', { deltaX, deltaY: 0, bubbles: true, cancelable: true }));
		}
		expect(ctx.selected).toEqual([1]);
		now += 130;
		vi.advanceTimersByTime(130);
		expect(ctx.selected).toEqual([1, 0]);
	});

	it('yields rightward swipe on Main when a detail sub-page owns Predictive Back', () => {
		const ctx = mountPager(0, 390, { canDeferEdgeRight: () => true });
		dispatchTouch(ctx.viewport, 'touchstart', [makeTouch(ctx.viewport, 80, 400)]);
		const move = dispatchTouch(ctx.viewport, 'touchmove', [makeTouch(ctx.viewport, 240, 400)]);
		expect(move.defaultPrevented).toBe(false);
		expect(ctx.states).toEqual([]);
		dispatchTouch(ctx.viewport, 'touchend', [], [makeTouch(ctx.viewport, 240, 400)]);
		expect(ctx.selected).toEqual([]);
	});

	it('ignores pinch-zoom wheel events (ctrlKey/metaKey) and snaps back incomplete wheel nudges', () => {
		vi.useFakeTimers();
		let now = 1000;
		vi.spyOn(performance, 'now').mockImplementation(() => now);

		const ctx = mountPager(1, 1360);

		const pinch = new WheelEvent('wheel', { deltaX: -160, deltaY: 0, ctrlKey: true, bubbles: true, cancelable: true });
		if (!pinch.ctrlKey) Object.defineProperty(pinch, 'ctrlKey', { value: true });
		ctx.viewport.dispatchEvent(pinch);
		expect(pinch.defaultPrevented).toBe(false);
		expect(ctx.selected).toEqual([]);

		now += 200;
		const nudge = new WheelEvent('wheel', { deltaX: -35, deltaY: 0, bubbles: true, cancelable: true });
		ctx.viewport.dispatchEvent(nudge);
		expect(nudge.defaultPrevented).toBe(true);
		expect(ctx.states.at(-1)?.dragging).toBe(true);

		now += 150;
		vi.advanceTimersByTime(150);
		expect(ctx.states.at(-1)).toEqual({ dragging: false, dragX: 0, dragWidth: 0 });
		expect(ctx.selected).toEqual([]);
	});

	it('prevents inner horizontal scroll momentum from spilling into a workspace switch', () => {
		vi.useFakeTimers();
		let now = 1000;
		vi.spyOn(performance, 'now').mockImplementation(() => now);

		const ctx = mountPager(2, 1360);
		const columnsViewport = document.createElement('div');
		columnsViewport.style.overflowX = 'auto';
		setMetrics(columnsViewport, { clientWidth: 1360, scrollWidth: 2600, scrollLeft: 60 });
		ctx.viewport.append(columnsViewport);

		const inner = new WheelEvent('wheel', { deltaX: -40, deltaY: 0, bubbles: true, cancelable: true });
		columnsViewport.dispatchEvent(inner);
		expect(inner.defaultPrevented).toBe(false);

		columnsViewport.scrollLeft = 0;
		for (let i = 0; i < 4; i++) {
			now += 16;
			columnsViewport.dispatchEvent(new WheelEvent('wheel', { deltaX: -50, deltaY: 0, bubbles: true, cancelable: true }));
		}
		now += 150;
		vi.advanceTimersByTime(150);
		expect(ctx.selected).toEqual([]);

		now += 300;
		for (let i = 0; i < 4; i++) {
			now += 16;
			columnsViewport.dispatchEvent(new WheelEvent('wheel', { deltaX: -50, deltaY: 0, bubbles: true, cancelable: true }));
		}
		now += 150;
		vi.advanceTimersByTime(150);
		expect(ctx.selected).toEqual([1]);
	});

	it('allows mouse drag on compact viewports (<1024px) but preserves text selection on desktop (>=1024px)', () => {
		const desktop = mountPager(1, 1360);
		desktop.viewport.dispatchEvent(new PointerEvent('pointerdown', { pointerId: 1, button: 0, isPrimary: true, pointerType: 'mouse', clientX: 80, clientY: 200, bubbles: true }));
		desktop.viewport.dispatchEvent(new PointerEvent('pointermove', { pointerId: 1, pointerType: 'mouse', clientX: 300, clientY: 200, bubbles: true }));
		desktop.viewport.dispatchEvent(new PointerEvent('pointerup', { pointerId: 1, pointerType: 'mouse', clientX: 300, clientY: 200, bubbles: true }));
		expect(desktop.selected).toEqual([]);
		cleanup?.();
		cleanup = undefined;

		const compact = mountPager(1, 390);
		compact.viewport.dispatchEvent(new PointerEvent('pointerdown', { pointerId: 2, button: 0, isPrimary: true, pointerType: 'mouse', clientX: 80, clientY: 200, bubbles: true }));
		compact.viewport.dispatchEvent(new PointerEvent('pointermove', { pointerId: 2, pointerType: 'mouse', clientX: 240, clientY: 200, bubbles: true }));
		expect(compact.selected).toEqual([]);
		compact.viewport.dispatchEvent(new PointerEvent('pointerup', { pointerId: 2, pointerType: 'mouse', clientX: 240, clientY: 200, bubbles: true }));
		expect(compact.selected).toEqual([0]);
	});

	it('does nothing when disabled (e.g. sidebar open)', () => {
		vi.useFakeTimers();
		const ctx = mountPager(1, 390, { disabled: true });
		dispatchTouch(ctx.viewport, 'touchstart', [makeTouch(ctx.viewport, 80, 400)]);
		dispatchTouch(ctx.viewport, 'touchmove', [makeTouch(ctx.viewport, 260, 400)]);
		dispatchTouch(ctx.viewport, 'touchend', [], [makeTouch(ctx.viewport, 260, 400)]);
		ctx.viewport.dispatchEvent(new WheelEvent('wheel', { deltaX: -200, deltaY: 0, bubbles: true, cancelable: true }));
		vi.advanceTimersByTime(200);
		expect(ctx.selected).toEqual([]);
	});
});
