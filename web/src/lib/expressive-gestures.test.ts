// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
	attachBottomSheetDismiss,
	attachPredictiveBack,
	type BottomSheetState,
	type PredictiveBackState
} from './expressive-gestures';

function makeTouch(target: EventTarget, clientX: number, clientY: number, identifier = 1): Touch {
	return { identifier, target, clientX, clientY, pageX: clientX, pageY: clientY, screenX: clientX, screenY: clientY, radiusX: 1, radiusY: 1, rotationAngle: 0, force: 1 } as Touch;
}

function dispatchTouch(
	target: EventTarget,
	type: 'touchstart' | 'touchmove' | 'touchend' | 'touchcancel',
	touches: Touch[],
	changedTouches: Touch[] = touches
) {
	const ev = new Event(type, { bubbles: true, cancelable: true }) as unknown as TouchEvent;
	Object.defineProperty(ev, 'touches', { value: touches });
	Object.defineProperty(ev, 'changedTouches', { value: changedTouches });
	Object.defineProperty(ev, 'targetTouches', { value: touches });
	target.dispatchEvent(ev);
	return ev;
}

describe('Material 3 Expressive Predictive Back', () => {
	let cleanup: (() => void) | undefined;

	afterEach(() => {
		cleanup?.();
		cleanup = undefined;
		document.body.innerHTML = '';
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	function mountBack(width = 390, enabled = true) {
		const container = document.createElement('div');
		Object.defineProperty(container, 'clientWidth', { configurable: true, value: width });
		vi.spyOn(container, 'getBoundingClientRect').mockReturnValue({
			left: 0, top: 0, right: width, bottom: 800, width, height: 800, x: 0, y: 0, toJSON: () => ({})
		});
		document.body.append(container);
		Object.defineProperty(window, 'innerWidth', { configurable: true, value: width });

		const states: PredictiveBackState[] = [];
		const commits: PredictiveBackState[] = [];
		const cancels: PredictiveBackState[] = [];

		cleanup = attachPredictiveBack(container, {
			isEnabled: () => enabled,
			onState: (s) => states.push(s),
			onCommit: (s) => commits.push(s),
			onCancel: (s) => cancels.push(s)
		});

		return { container, states, commits, cancels };
	}

	it('tracks live progress on touch swipe right and commits ONLY after finger up', () => {
		const ctx = mountBack(390);
		const article = document.createElement('article');
		ctx.container.append(article);

		dispatchTouch(article, 'touchstart', [makeTouch(article, 60, 320)]);
		const m1 = dispatchTouch(article, 'touchmove', [makeTouch(article, 120, 324)]);
		expect(m1.defaultPrevented).toBe(true);
		expect(ctx.states.at(-1)?.active).toBe(true);
		expect(ctx.commits).toHaveLength(0);

		dispatchTouch(article, 'touchmove', [makeTouch(article, 220, 330)]);
		expect(ctx.states.at(-1)?.willCommit).toBe(true);
		// Still must NOT commit while finger is down!
		expect(ctx.commits).toHaveLength(0);

		dispatchTouch(article, 'touchend', [], [makeTouch(article, 220, 330)]);
		expect(ctx.commits).toHaveLength(1);
		expect(ctx.cancels).toHaveLength(0);
	});

	it('cancels cleanly when dragged right and returned left before finger up', () => {
		const ctx = mountBack(390);
		dispatchTouch(ctx.container, 'touchstart', [makeTouch(ctx.container, 60, 300)]);
		dispatchTouch(ctx.container, 'touchmove', [makeTouch(ctx.container, 220, 300)]);
		expect(ctx.states.at(-1)?.willCommit).toBe(true);
		dispatchTouch(ctx.container, 'touchmove', [makeTouch(ctx.container, 80, 300)]);
		expect(ctx.states.at(-1)?.willCommit).toBe(false);
		dispatchTouch(ctx.container, 'touchend', [], [makeTouch(ctx.container, 80, 300)]);

		expect(ctx.commits).toHaveLength(0);
		expect(ctx.cancels).toHaveLength(1);
	});

	it('supports macOS trackpad horizontal wheel back gesture and commits ONLY on release', () => {
		vi.useFakeTimers();
		let now = 1000;
		vi.spyOn(performance, 'now').mockImplementation(() => now);

		const ctx = mountBack(1360);
		for (const deltaX of [-45, -50, -50]) {
			now += 16;
			const ev = new WheelEvent('wheel', { deltaX, deltaY: 0, clientY: 400, bubbles: true, cancelable: true });
			ctx.container.dispatchEvent(ev);
			expect(ev.defaultPrevented).toBe(true);
		}
		expect(ctx.states.at(-1)?.active).toBe(true);
		expect(ctx.states.at(-1)?.willCommit).toBe(true);
		expect(ctx.commits).toHaveLength(0);

		now += 130;
		vi.advanceTimersByTime(130);
		expect(ctx.commits).toHaveLength(1);
	});

	it('respects inner horizontal scrollers (e.g. wide hypothesis data table)', () => {
		const ctx = mountBack(390);
		const grid = document.createElement('div');
		grid.style.overflowX = 'auto';
		Object.defineProperty(grid, 'clientWidth', { configurable: true, value: 360 });
		Object.defineProperty(grid, 'scrollWidth', { configurable: true, value: 900 });
		Object.defineProperty(grid, 'scrollLeft', { configurable: true, writable: true, value: 120 });
		ctx.container.append(grid);

		dispatchTouch(grid, 'touchstart', [makeTouch(grid, 60, 300)]);
		const m = dispatchTouch(grid, 'touchmove', [makeTouch(grid, 220, 300)]);
		expect(m.defaultPrevented).toBe(false);
		dispatchTouch(grid, 'touchend', [], [makeTouch(grid, 220, 300)]);
		expect(ctx.commits).toHaveLength(0);
	});
});

describe('Material 3 Expressive bottom-sheet dismiss from all content', () => {
	let cleanup: (() => void) | undefined;

	afterEach(() => {
		cleanup?.();
		cleanup = undefined;
		document.body.innerHTML = '';
		vi.restoreAllMocks();
	});

	function mountSheet(scrollTop = 0) {
		const sheet = document.createElement('aside');
		vi.spyOn(sheet, 'getBoundingClientRect').mockReturnValue({
			left: 0, top: 100, right: 390, bottom: 700, width: 390, height: 600, x: 0, y: 100, toJSON: () => ({})
		});
		const header = document.createElement('header');
		header.className = 'sb-header';
		const body = document.createElement('div');
		body.className = 'sb-body';
		body.style.overflowY = 'auto';
		Object.defineProperty(body, 'clientHeight', { configurable: true, value: 520 });
		Object.defineProperty(body, 'scrollHeight', { configurable: true, value: 1400 });
		Object.defineProperty(body, 'scrollTop', { configurable: true, writable: true, value: scrollTop });

		const itemBtn = document.createElement('button');
		itemBtn.textContent = 'Record row';
		body.append(itemBtn);
		sheet.append(header, body);
		document.body.append(sheet);
		Object.defineProperty(window, 'innerWidth', { configurable: true, value: 390 });

		const states: BottomSheetState[] = [];
		const dismissed: BottomSheetState[] = [];
		const cancelled: BottomSheetState[] = [];

		cleanup = attachBottomSheetDismiss(sheet, {
			isEnabled: () => true,
			handleSelector: '.sb-header',
			mouseMaxWidth: 768,
			onState: (s) => states.push(s),
			onDismiss: (s) => dismissed.push(s),
			onCancel: (s) => cancelled.push(s)
		});

		return { sheet, header, body, itemBtn, states, dismissed, cancelled };
	}

	it('closes by dragging down directly on interactive buttons/content when scrolled to top (only on finger up)', () => {
		const ctx = mountSheet(0);
		const onClick = vi.fn();
		ctx.itemBtn.addEventListener('click', onClick);

		dispatchTouch(ctx.itemBtn, 'touchstart', [makeTouch(ctx.itemBtn, 160, 260)]);
		const m1 = dispatchTouch(ctx.itemBtn, 'touchmove', [makeTouch(ctx.itemBtn, 162, 320)]);
		expect(m1.defaultPrevented).toBe(true);
		expect(ctx.states.at(-1)?.dragging).toBe(true);

		dispatchTouch(ctx.itemBtn, 'touchmove', [makeTouch(ctx.itemBtn, 164, 480)]);
		expect(ctx.states.at(-1)?.willDismiss).toBe(true);
		// Must NOT dismiss before finger up!
		expect(ctx.dismissed).toHaveLength(0);

		dispatchTouch(ctx.itemBtn, 'touchend', [], [makeTouch(ctx.itemBtn, 164, 480)]);
		expect(ctx.dismissed).toHaveLength(1);

		// Stray synthetic click right after drag must be suppressed.
		ctx.itemBtn.click();
		expect(onClick).not.toHaveBeenCalled();
	});

	it('lets content scroll naturally when body is not scrolled to top', () => {
		const ctx = mountSheet(180);
		dispatchTouch(ctx.itemBtn, 'touchstart', [makeTouch(ctx.itemBtn, 160, 260)]);
		const m = dispatchTouch(ctx.itemBtn, 'touchmove', [makeTouch(ctx.itemBtn, 160, 480)]);
		expect(m.defaultPrevented).toBe(false);
		dispatchTouch(ctx.itemBtn, 'touchend', [], [makeTouch(ctx.itemBtn, 160, 480)]);
		expect(ctx.dismissed).toHaveLength(0);
		expect(ctx.states).toHaveLength(0);
	});

	it('applies M3 Expressive upward rubber-band on handle drag up and snaps back on release', () => {
		const ctx = mountSheet(0);
		dispatchTouch(ctx.header, 'touchstart', [makeTouch(ctx.header, 195, 130)]);
		const m = dispatchTouch(ctx.header, 'touchmove', [makeTouch(ctx.header, 195, 60)]);
		expect(m.defaultPrevented).toBe(true);
		expect(ctx.states.at(-1)?.offsetY).toBeLessThan(0);
		expect(ctx.states.at(-1)?.offsetY).toBeGreaterThan(-25);

		dispatchTouch(ctx.header, 'touchend', [], [makeTouch(ctx.header, 195, 60)]);
		expect(ctx.dismissed).toHaveLength(0);
		expect(ctx.cancelled).toHaveLength(1);
	});
});
