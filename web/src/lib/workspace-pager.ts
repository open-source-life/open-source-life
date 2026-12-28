import { rubberBand } from './motion';

export interface WorkspacePagerState {
	dragging: boolean;
	dragX: number;
	dragWidth: number;
}

export interface WorkspacePagerOptions {
	getIndex: () => number;
	getCount: () => number;
	isDisabled: () => boolean;
	/** Return true when index === 0 has an active sub-page that owns rightward Predictive Back. */
	canDeferEdgeRight?: () => boolean;
	onState: (state: WorkspacePagerState) => void;
	onPrepareIndex: (index: number) => void;
	onSelectIndex: (index: number) => void;
}

const EXCLUDED_TOUCH_SELECTOR =
	'input, select, textarea, [contenteditable="true"], .cm-editor, .osl-tl-map-card, .osl-tl-col-head, .osl-tl-col-resize, .osl-tl-waveform, .wiki-versions-scroll, [data-no-pager-swipe]';

const EXCLUDED_WHEEL_SELECTOR =
	'input, select, textarea, [contenteditable="true"], .cm-editor, .osl-tl-map-card, [data-no-pager-swipe]';

const EXCLUDED_MOUSE_SELECTOR =
	`${EXCLUDED_TOUCH_SELECTOR}, pre, table`;

const HORIZONTAL_LOCK_PX = 6;
const VERTICAL_LOCK_PX = 8;
const AXIS_RATIO = 1.15;
const WHEEL_AXIS_RATIO = 1.25;
const CLICK_SUPPRESS_MS = 360;
const WHEEL_RELEASE_MS = 120;
const INNER_SCROLL_GUARD_MS = 220;
const VERTICAL_WHEEL_GUARD_MS = 140;
const INERTIA_GAP_MS = 170;
const INERTIA_MAX_MS = 900;
const REVERSE_BREAK_MS = 180;

export function elementFromEventTarget(target: EventTarget | null): HTMLElement | null {
	if (target instanceof HTMLElement) return target;
	if (target instanceof Node) return target.parentElement;
	return null;
}

/**
 * Returns true if any ancestor between `target` and `boundary` (exclusive) can
 * scroll horizontally in `scrollDeltaX` direction (> 0 scrolls right, < 0 scrolls left).
 */
export function canAncestorScrollHorizontally(
	target: EventTarget | null,
	boundary: HTMLElement,
	scrollDeltaX: number
): boolean {
	if (scrollDeltaX === 0) return false;
	let node = elementFromEventTarget(target);
	while (node && node !== boundary) {
		const maxScroll = node.scrollWidth - node.clientWidth;
		if (maxScroll > 1) {
			const overflowX = typeof window !== 'undefined' ? window.getComputedStyle(node).overflowX : '';
			if (overflowX === 'auto' || overflowX === 'scroll' || overflowX === 'overlay') {
				if (scrollDeltaX > 0 && node.scrollLeft < maxScroll - 2) return true;
				if (scrollDeltaX < 0 && node.scrollLeft > 2) return true;
			}
		}
		node = node.parentElement;
	}
	return false;
}

/**
 * Returns true if any ancestor between `target` and `boundary` (inclusive of boundary's
 * scrollable children, exclusive of boundary itself) can scroll vertically in `scrollDeltaY`
 * direction (< 0 scrolls up toward top, > 0 scrolls down).
 */
export function canAncestorScrollVertically(
	target: EventTarget | null,
	boundary: HTMLElement,
	scrollDeltaY: number
): boolean {
	if (scrollDeltaY === 0) return false;
	let node = elementFromEventTarget(target);
	while (node && node !== boundary) {
		const maxScroll = node.scrollHeight - node.clientHeight;
		if (maxScroll > 1) {
			const overflowY = typeof window !== 'undefined' ? window.getComputedStyle(node).overflowY : '';
			if (overflowY === 'auto' || overflowY === 'scroll' || overflowY === 'overlay') {
				if (scrollDeltaY < 0 && node.scrollTop > 1) return true;
				if (scrollDeltaY > 0 && node.scrollTop < maxScroll - 1) return true;
			}
		}
		node = node.parentElement;
	}
	return false;
}

export function normalizeWheelDelta(delta: number, deltaMode: number, pageExtent: number): number {
	if (deltaMode === 1) return delta * 32;
	if (deltaMode === 2) return delta * pageExtent;
	return delta;
}

function applyEdgeDrag(dx: number, index: number, count: number, width: number): number {
	const edgeLimit = Math.min(72, width * 0.15);
	if (dx > 0 && index === 0) return rubberBand(dx, edgeLimit);
	if (dx < 0 && index >= count - 1) return rubberBand(dx, edgeLimit);
	return Math.max(-width, Math.min(width, dx));
}

function shouldCommitRelease(
	dx: number,
	width: number,
	recentVelocity: number,
	avgVelocity: number,
	isWheel = false
): boolean {
	if (width <= 0 || dx === 0) return false;
	// Never commit if the user actively reversed direction right before releasing.
	if (Math.abs(recentVelocity) > 0.25 && Math.sign(recentVelocity) !== Math.sign(dx)) {
		return false;
	}
	const distanceThreshold = isWheel ? Math.min(140, Math.max(68, width * 0.2)) : width * 0.24;
	if (Math.abs(dx) >= distanceThreshold) return true;
	const sameDirRecent = Math.sign(recentVelocity) === Math.sign(dx) ? Math.abs(recentVelocity) : 0;
	return Math.abs(dx) > 40 && Math.max(sameDirRecent, avgVelocity) > 0.4;
}

interface DragSession {
	source: 'touch' | 'pointer';
	id: number;
	startX: number;
	startY: number;
	lastX: number;
	lastTime: number;
	recentVelocity: number;
	startTime: number;
	target: EventTarget | null;
	mode: 'pending' | 'page' | 'ignore';
}

interface WheelSession {
	rawDx: number;
	dragX: number;
	width: number;
	startTime: number;
	lastTime: number;
	recentVelocity: number;
	idleTimer: ReturnType<typeof setTimeout> | null;
}

interface WheelInertiaLock {
	sign: number;
	committedAt: number;
	lastEventAt: number;
}

/**
 * Universal horizontal workspace switcher for touchscreens (Android/iOS/tablets),
 * trackpads & horizontal wheels (macOS/desktop at any width), and narrow-viewport mouse drag.
 * Always tracks live 1:1 under the user's fingers and commits ONLY upon gesture release.
 */
export function attachWorkspacePager(viewport: HTMLElement, options: WorkspacePagerOptions): () => void {
	let drag: DragSession | null = null;
	let wheel: WheelSession | null = null;
	let inertiaLock: WheelInertiaLock | null = null;
	let lastInnerHorizontalAt = -Infinity;
	let lastVerticalWheelAt = -Infinity;
	let suppressClickUntil = 0;
	let currentDragX = 0;
	let currentDragWidth = 0;

	const emitIdle = () => {
		currentDragX = 0;
		currentDragWidth = 0;
		options.onState({ dragging: false, dragX: 0, dragWidth: 0 });
	};

	const emitDrag = (dx: number, width: number) => {
		currentDragX = dx;
		currentDragWidth = width;
		options.onState({ dragging: true, dragX: dx, dragWidth: width });
	};

	const cancelWheel = () => {
		if (!wheel) return;
		if (wheel.idleTimer) clearTimeout(wheel.idleTimer);
		wheel = null;
		emitIdle();
	};

	const settleWheelOnRelease = () => {
		if (!wheel) return;
		const session = wheel;
		wheel = null;
		const now = performance.now();
		const index = options.getIndex();
		const count = options.getCount();
		const dx = session.dragX;
		const nextIndex = index + (dx < 0 ? 1 : -1);
		const elapsed = Math.max(1, now - session.startTime);
		const avgVelocity = Math.abs(dx) / elapsed;

		emitIdle();

		if (
			nextIndex >= 0 &&
			nextIndex < count &&
			shouldCommitRelease(dx, session.width, session.recentVelocity, avgVelocity, true)
		) {
			// deltaX sign is opposite of dragX sign.
			inertiaLock = { sign: dx < 0 ? 1 : -1, committedAt: now, lastEventAt: now };
			options.onSelectIndex(nextIndex);
		}
	};

	const cancelDrag = (releasePointer = true) => {
		if (!drag) return;
		const prev = drag;
		drag = null;
		if (releasePointer && prev.source === 'pointer') {
			try {
				if (viewport.hasPointerCapture?.(prev.id)) viewport.releasePointerCapture(prev.id);
			} catch {}
		}
		if (prev.mode === 'page') emitIdle();
	};

	const prepareForDx = (dx: number) => {
		const index = options.getIndex();
		const count = options.getCount();
		if (dx < -4 && index + 1 < count) options.onPrepareIndex(index + 1);
		else if (dx > 4 && index - 1 >= 0) options.onPrepareIndex(index - 1);
	};

	const beginPageDrag = (session: DragSession, dx: number, now: number) => {
		const index = options.getIndex();
		const count = options.getCount();
		// If Main has a sub-page open (e.g. hypothesis details), yield rightward swipe to Predictive Back.
		if (dx > 0 && index === 0 && options.canDeferEdgeRight?.()) {
			session.mode = 'ignore';
			return false;
		}
		// Swiping left (dx < 0) scrolls inner content right (positive scrollDeltaX).
		const scrollDeltaX = -dx;
		if (canAncestorScrollHorizontally(session.target, viewport, scrollDeltaX)) {
			session.mode = 'ignore';
			return false;
		}
		cancelWheel();
		session.mode = 'page';
		session.lastX = session.startX + dx;
		session.lastTime = now;
		const width = viewport.clientWidth || window.innerWidth;
		const nextIndex = index + (dx < 0 ? 1 : -1);
		if (nextIndex >= 0 && nextIndex < count) options.onPrepareIndex(nextIndex);
		emitDrag(applyEdgeDrag(dx, index, count, width), width);
		return true;
	};

	const updateDragSample = (session: DragSession, clientX: number, clientY: number, now: number): boolean => {
		const dx = clientX - session.startX;
		const dy = clientY - session.startY;
		if (session.mode === 'pending') {
			if (Math.abs(dy) > VERTICAL_LOCK_PX && Math.abs(dy) > Math.abs(dx) * AXIS_RATIO) {
				session.mode = 'ignore';
				return false;
			}
			if (Math.abs(dx) < HORIZONTAL_LOCK_PX || Math.abs(dx) < Math.abs(dy) * AXIS_RATIO) {
				return false;
			}
			if (!beginPageDrag(session, dx, now)) return false;
			return true;
		}
		if (session.mode !== 'page') return false;

		const dt = now - session.lastTime;
		if (dt > 0) {
			const instant = (clientX - session.lastX) / dt;
			session.recentVelocity = session.recentVelocity === 0 ? instant : session.recentVelocity * 0.55 + instant * 0.45;
			session.lastX = clientX;
			session.lastTime = now;
		}
		const width = currentDragWidth || viewport.clientWidth || window.innerWidth;
		const mapped = applyEdgeDrag(dx, options.getIndex(), options.getCount(), width);
		emitDrag(mapped, width);
		prepareForDx(mapped);
		return true;
	};

	const finishDrag = (commitEligible: boolean) => {
		if (!drag) return;
		const session = drag;
		const dx = currentDragX;
		const width = currentDragWidth || viewport.clientWidth || window.innerWidth;
		drag = null;

		if (session.source === 'pointer') {
			try {
				if (viewport.hasPointerCapture?.(session.id)) viewport.releasePointerCapture(session.id);
			} catch {}
		}

		if (session.mode !== 'page') return;

		emitIdle();
		suppressClickUntil = performance.now() + CLICK_SUPPRESS_MS;

		if (commitEligible && width > 0) {
			const index = options.getIndex();
			const count = options.getCount();
			const nextIndex = index + (dx < 0 ? 1 : -1);
			if (nextIndex >= 0 && nextIndex < count) {
				const elapsed = Math.max(1, performance.now() - session.startTime);
				const avgVelocity = Math.abs(dx) / elapsed;
				if (shouldCommitRelease(dx, width, session.recentVelocity, avgVelocity, false)) {
					options.onSelectIndex(nextIndex);
				}
			}
		}
	};

	// --- Touch channel (Android, iOS, touch tablets & touch laptops at any width) ---

	const onTouchStart = (event: TouchEvent) => {
		if (options.isDisabled() || event.touches.length !== 1) {
			cancelDrag();
			return;
		}
		const target = elementFromEventTarget(event.target);
		if (target?.closest(EXCLUDED_TOUCH_SELECTOR)) return;
		const touch = event.touches[0];
		const now = performance.now();
		drag = {
			source: 'touch',
			id: touch.identifier,
			startX: touch.clientX,
			startY: touch.clientY,
			lastX: touch.clientX,
			lastTime: now,
			recentVelocity: 0,
			startTime: now,
			target: event.target,
			mode: 'pending'
		};
	};

	const onTouchMove = (event: TouchEvent) => {
		if (!drag || drag.source !== 'touch') return;
		if (event.touches.length !== 1) {
			cancelDrag();
			return;
		}
		let touch: Touch | undefined;
		for (let i = 0; i < event.touches.length; i++) {
			if (event.touches[i].identifier === drag.id) {
				touch = event.touches[i];
				break;
			}
		}
		if (!touch) return;
		if (updateDragSample(drag, touch.clientX, touch.clientY, performance.now())) {
			if (event.cancelable) event.preventDefault();
		}
	};

	const onTouchEnd = (event: TouchEvent) => {
		if (!drag || drag.source !== 'touch') return;
		for (let i = 0; i < event.touches.length; i++) {
			if (event.touches[i].identifier === drag.id) return;
		}
		finishDrag(true);
	};

	const onTouchCancel = () => {
		if (drag?.source === 'touch') finishDrag(false);
	};

	// --- Pointer channel (mouse drag on compact viewports, pen drag at any width) ---

	const onPointerDown = (event: PointerEvent) => {
		if (event.pointerType === 'touch') return;
		if (!event.isPrimary || event.button !== 0 || options.isDisabled()) return;
		if (event.pointerType === 'mouse' && window.innerWidth >= 1024) return;
		const target = elementFromEventTarget(event.target);
		if (target?.closest(EXCLUDED_MOUSE_SELECTOR)) return;
		const now = performance.now();
		drag = {
			source: 'pointer',
			id: event.pointerId,
			startX: event.clientX,
			startY: event.clientY,
			lastX: event.clientX,
			lastTime: now,
			recentVelocity: 0,
			startTime: now,
			target: event.target,
			mode: 'pending'
		};
	};

	const onPointerMove = (event: PointerEvent) => {
		if (!drag || drag.source !== 'pointer' || event.pointerId !== drag.id) return;
		const wasPending = drag.mode === 'pending';
		if (updateDragSample(drag, event.clientX, event.clientY, performance.now())) {
			if (wasPending) {
				try {
					viewport.setPointerCapture?.(event.pointerId);
				} catch {}
			}
			event.preventDefault();
		}
	};

	const onPointerUp = (event: PointerEvent) => {
		if (drag?.source === 'pointer' && event.pointerId === drag.id) finishDrag(true);
	};

	const onPointerCancel = (event: PointerEvent) => {
		if (drag?.source === 'pointer' && event.pointerId === drag.id) finishDrag(false);
	};

	// --- Wheel / trackpad channel (macOS, desktop trackpads & horizontal wheels at any width) ---

	const onWheel = (event: WheelEvent) => {
		if (event.defaultPrevented || event.ctrlKey || event.metaKey || options.isDisabled() || drag) return;

		// Fast path for vertical scrolling: decide before ANY DOM queries (closest / clientWidth)
		// so 120Hz trackpad scrolling stays completely off the layout/style path.
		const rawX = event.deltaX;
		const rawY = event.deltaY;
		if (event.deltaMode === 0) {
			if (Math.abs(rawX) < 0.5 && Math.abs(rawY) < 0.5) return;
			if (Math.abs(rawX) <= Math.abs(rawY) * WHEEL_AXIS_RATIO) {
				if (wheel) {
					if (event.cancelable) event.preventDefault();
					return;
				}
				if (Math.abs(rawY) > 0.5) lastVerticalWheelAt = performance.now();
				return;
			}
		}

		const target = elementFromEventTarget(event.target);
		if (target?.closest(EXCLUDED_WHEEL_SELECTOR)) return;

		const width = viewport.clientWidth || window.innerWidth;
		const deltaX = normalizeWheelDelta(rawX, event.deltaMode, width);
		const deltaY = normalizeWheelDelta(rawY, event.deltaMode, width);
		const now = performance.now();

		if (Math.abs(deltaX) < 0.5 && Math.abs(deltaY) < 0.5) return;

		// Keep vertical scrolling untouched unless already mid-horizontal wheel drag.
		if (Math.abs(deltaX) <= Math.abs(deltaY) * WHEEL_AXIS_RATIO) {
			if (wheel) {
				if (event.cancelable) event.preventDefault();
				return;
			}
			if (Math.abs(deltaY) > 0.5) lastVerticalWheelAt = now;
			return;
		}

		// Absorb remaining macOS trackpad inertia after committing a workspace switch.
		if (inertiaLock) {
			const sameDir = Math.sign(deltaX) === inertiaLock.sign;
			const gap = now - inertiaLock.lastEventAt;
			const total = now - inertiaLock.committedAt;
			if (sameDir && gap < INERTIA_GAP_MS && total < INERTIA_MAX_MS) {
				inertiaLock.lastEventAt = now;
				if (event.cancelable) event.preventDefault();
				return;
			}
			if (!sameDir && total < REVERSE_BREAK_MS) {
				if (event.cancelable) event.preventDefault();
				return;
			}
			inertiaLock = null;
		}

		const index = options.getIndex();
		const count = options.getCount();

		// Yield rightward swipe at Main when a detail sub-page owns Predictive Back.
		if (!wheel && deltaX < 0 && index === 0 && options.canDeferEdgeRight?.()) {
			return;
		}

		// Let inner horizontal scrollers (Columns grid, wide tables, code blocks) scroll naturally.
		if (!wheel && canAncestorScrollHorizontally(event.target, viewport, deltaX)) {
			lastInnerHorizontalAt = now;
			return;
		}

		// Do not spill momentum from an inner horizontal scroll or vertical scroll into a view switch.
		if (!wheel && now - lastInnerHorizontalAt < INNER_SCROLL_GUARD_MS) {
			lastInnerHorizontalAt = now;
			if (event.cancelable) event.preventDefault();
			return;
		}
		if (!wheel && now - lastVerticalWheelAt < VERTICAL_WHEEL_GUARD_MS) {
			return;
		}

		if (event.cancelable) event.preventDefault();

		if (!wheel) {
			const rawDx = -deltaX;
			const dragX = applyEdgeDrag(rawDx, index, count, width);
			wheel = {
				rawDx,
				dragX,
				width,
				startTime: now,
				lastTime: now,
				recentVelocity: 0,
				idleTimer: null
			};
		} else {
			const dt = Math.max(1, now - wheel.lastTime);
			const instant = -deltaX / dt;
			wheel.recentVelocity = wheel.recentVelocity === 0 ? instant : wheel.recentVelocity * 0.55 + instant * 0.45;
			wheel.lastTime = now;
			wheel.rawDx = Math.max(-width * 1.2, Math.min(width * 1.2, wheel.rawDx - deltaX));
			wheel.dragX = applyEdgeDrag(wheel.rawDx, index, count, width);
			wheel.width = width;
			if (wheel.idleTimer) clearTimeout(wheel.idleTimer);
		}

		prepareForDx(wheel.dragX);
		emitDrag(wheel.dragX, width);

		// NEVER commit while fingers are still driving wheel events; commit only on release.
		wheel.idleTimer = setTimeout(settleWheelOnRelease, WHEEL_RELEASE_MS);
	};

	const onClickCapture = (event: MouseEvent) => {
		if (performance.now() < suppressClickUntil) {
			event.preventDefault();
			event.stopPropagation();
		}
	};

	viewport.addEventListener('touchstart', onTouchStart, { passive: true });
	viewport.addEventListener('touchmove', onTouchMove, { passive: false });
	viewport.addEventListener('touchend', onTouchEnd, { passive: true });
	viewport.addEventListener('touchcancel', onTouchCancel, { passive: true });
	viewport.addEventListener('pointerdown', onPointerDown);
	viewport.addEventListener('pointermove', onPointerMove);
	viewport.addEventListener('pointerup', onPointerUp);
	viewport.addEventListener('pointercancel', onPointerCancel);
	viewport.addEventListener('wheel', onWheel, { passive: false });
	viewport.addEventListener('click', onClickCapture, true);

	return () => {
		cancelDrag();
		cancelWheel();
		viewport.removeEventListener('touchstart', onTouchStart);
		viewport.removeEventListener('touchmove', onTouchMove);
		viewport.removeEventListener('touchend', onTouchEnd);
		viewport.removeEventListener('touchcancel', onTouchCancel);
		viewport.removeEventListener('pointerdown', onPointerDown);
		viewport.removeEventListener('pointermove', onPointerMove);
		viewport.removeEventListener('pointerup', onPointerUp);
		viewport.removeEventListener('pointercancel', onPointerCancel);
		viewport.removeEventListener('wheel', onWheel);
		viewport.removeEventListener('click', onClickCapture, true);
	};
}
