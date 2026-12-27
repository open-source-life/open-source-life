import { rubberBand } from './motion';
import {
	canAncestorScrollHorizontally,
	canAncestorScrollVertically,
	elementFromEventTarget,
	normalizeWheelDelta
} from './workspace-pager';

export interface PredictiveBackState {
	active: boolean;
	/** 0..1 smooth Material 3 Expressive predictive-back progress */
	progress: number;
	dx: number;
	/** Vertical anchor in container coordinates for the floating back edge pill */
	anchorY: number;
	willCommit: boolean;
	width: number;
}

export interface PredictiveBackOptions {
	isEnabled: () => boolean;
	onState: (state: PredictiveBackState) => void;
	onCommit: (state: PredictiveBackState) => void;
	onCancel?: (state: PredictiveBackState) => void;
}

export interface BottomSheetState {
	dragging: boolean;
	/** > 0 dragging down toward dismiss; < 0 subtle M3 upward rubber-band on handle */
	offsetY: number;
	/** 0..1 normalized dismiss progress */
	progress: number;
	willDismiss: boolean;
}

export interface BottomSheetDismissOptions {
	isEnabled: () => boolean;
	/** Selector for the drag handle/header where upward rubber-band and always-drag are enabled */
	handleSelector?: string;
	/** Allow mouse pointer drag at or below this viewport width (default: 768) */
	mouseMaxWidth?: number;
	onState: (state: BottomSheetState) => void;
	onDismiss: (state: BottomSheetState) => void;
	onCancel?: (state: BottomSheetState) => void;
}

const IDLE_BACK: PredictiveBackState = {
	active: false,
	progress: 0,
	dx: 0,
	anchorY: 0,
	willCommit: false,
	width: 0
};

const IDLE_SHEET: BottomSheetState = {
	dragging: false,
	offsetY: 0,
	progress: 0,
	willDismiss: false
};

const BACK_EXCLUDED_SELECTOR =
	'input, select, textarea, [contenteditable="true"], .cm-editor, .osl-tl-map-card, .osl-tl-waveform, [data-no-back-swipe]';

const SHEET_EXCLUDED_SELECTOR =
	'textarea, [contenteditable="true"], .cm-editor, input[type="range"], .osl-tl-map-card, .osl-tl-waveform, .sb-resize-handle, [data-no-sheet-drag]';

const LOCK_PX = 6;
const CROSS_LOCK_PX = 8;
const AXIS_RATIO = 1.15;
const WHEEL_AXIS_RATIO = 1.25;
const CLICK_SUPPRESS_MS = 360;
const WHEEL_RELEASE_MS = 120;
const INNER_SCROLL_GUARD_MS = 220;
const VERTICAL_WHEEL_GUARD_MS = 140;

function backProgressForDx(dx: number, width: number, isWheel: boolean): number {
	if (dx <= 0 || width <= 0) return 0;
	const fullSpan = isWheel ? Math.min(340, Math.max(180, width * 0.45)) : Math.max(220, width * 0.72);
	// Smooth concave ease matching M3 Predictive Back deceleration feel.
	const linear = Math.min(1, dx / fullSpan);
	return 1 - Math.pow(1 - linear, 1.45);
}

function backCommitThreshold(width: number, isWheel: boolean): number {
	if (isWheel) return Math.min(110, Math.max(64, width * 0.16));
	return Math.min(140, Math.max(76, width * 0.24));
}

/**
 * Material 3 Expressive Predictive Back gesture for appeared/drilled-in detail pages.
 * Works via touch (Android/iOS/tablets at any width), trackpad horizontal swipe (macOS/desktop),
 * and compact-viewport mouse drag. Tracks live 1:1 and commits ONLY upon finger/gesture release.
 */
export function attachPredictiveBack(container: HTMLElement, options: PredictiveBackOptions): () => void {
	let drag: {
		source: 'touch' | 'pointer';
		id: number;
		startX: number;
		startY: number;
		lastX: number;
		lastTime: number;
		recentVelocity: number;
		startTime: number;
		anchorY: number;
		target: EventTarget | null;
		mode: 'pending' | 'active' | 'ignore';
	} | null = null;

	let wheel: {
		dx: number;
		width: number;
		anchorY: number;
		startTime: number;
		lastTime: number;
		recentVelocity: number;
		idleTimer: ReturnType<typeof setTimeout> | null;
	} | null = null;

	let lastState: PredictiveBackState = IDLE_BACK;
	let lastInnerHorizontalAt = -Infinity;
	let lastVerticalWheelAt = -Infinity;
	let suppressClickUntil = 0;

	const emit = (state: PredictiveBackState) => {
		lastState = state;
		options.onState(state);
	};

	const computeAnchorY = (clientY: number): number => {
		const rect = container.getBoundingClientRect();
		const rel = clientY - rect.top;
		const min = 72;
		const max = Math.max(min, rect.height - 72);
		return Math.max(min, Math.min(max, rel || rect.height * 0.45));
	};

	const cancelWheel = (notifyCancel = false) => {
		if (!wheel) return;
		if (wheel.idleTimer) clearTimeout(wheel.idleTimer);
		const prev = lastState;
		wheel = null;
		emit(IDLE_BACK);
		if (notifyCancel && prev.active) options.onCancel?.(prev);
	};

	const settleWheelOnRelease = () => {
		if (!wheel) return;
		const session = wheel;
		wheel = null;
		const prev = lastState;
		const elapsed = Math.max(1, performance.now() - session.startTime);
		const avgVelocity = session.dx / elapsed;
		const reversing = session.recentVelocity < -0.25;
		const commit =
			!reversing &&
			(session.dx >= backCommitThreshold(session.width, true) ||
				(session.dx > 40 && Math.max(session.recentVelocity, avgVelocity) > 0.4));
		emit(IDLE_BACK);
		if (commit) options.onCommit(prev);
		else options.onCancel?.(prev);
	};

	const cancelDrag = (releasePointer = true, notifyCancel = false) => {
		if (!drag) return;
		const prev = drag;
		const prevState = lastState;
		drag = null;
		if (releasePointer && prev.source === 'pointer') {
			try {
				if (container.hasPointerCapture?.(prev.id)) container.releasePointerCapture(prev.id);
			} catch {}
		}
		if (prev.mode === 'active') {
			emit(IDLE_BACK);
			if (notifyCancel) options.onCancel?.(prevState);
		}
	};

	const updateSample = (
		session: NonNullable<typeof drag>,
		clientX: number,
		clientY: number,
		now: number
	): boolean => {
		const dx = clientX - session.startX;
		const dy = clientY - session.startY;
		if (session.mode === 'pending') {
			if (Math.abs(dy) > CROSS_LOCK_PX && Math.abs(dy) > Math.abs(dx) * AXIS_RATIO) {
				session.mode = 'ignore';
				return false;
			}
			// Predictive Back only triggers on rightward swipe (dx > 0).
			if (dx < -LOCK_PX && Math.abs(dx) >= Math.abs(dy) * AXIS_RATIO) {
				session.mode = 'ignore';
				return false;
			}
			if (dx < LOCK_PX || dx < Math.abs(dy) * AXIS_RATIO) {
				return false;
			}
			if (canAncestorScrollHorizontally(session.target, container, -dx)) {
				session.mode = 'ignore';
				return false;
			}
			cancelWheel(false);
			session.mode = 'active';
			session.lastX = clientX;
			session.lastTime = now;
		}
		if (session.mode !== 'active') return false;

		const dt = now - session.lastTime;
		if (dt > 0) {
			const instant = (clientX - session.lastX) / dt;
			session.recentVelocity = session.recentVelocity === 0 ? instant : session.recentVelocity * 0.55 + instant * 0.45;
			session.lastX = clientX;
			session.lastTime = now;
		}
		const width = container.clientWidth || window.innerWidth;
		const clampedDx = Math.max(0, dx);
		const progress = backProgressForDx(clampedDx, width, false);
		const willCommit = clampedDx >= backCommitThreshold(width, false);
		emit({
			active: true,
			progress,
			dx: clampedDx,
			anchorY: session.anchorY,
			willCommit,
			width
		});
		return true;
	};

	const finishDrag = (commitEligible: boolean) => {
		if (!drag) return;
		const session = drag;
		const prevState = lastState;
		drag = null;

		if (session.source === 'pointer') {
			try {
				if (container.hasPointerCapture?.(session.id)) container.releasePointerCapture(session.id);
			} catch {}
		}

		if (session.mode !== 'active') return;

		suppressClickUntil = performance.now() + CLICK_SUPPRESS_MS;
		emit(IDLE_BACK);

		if (commitEligible && prevState.width > 0) {
			const elapsed = Math.max(1, performance.now() - session.startTime);
			const avgVelocity = prevState.dx / elapsed;
			const reversing = session.recentVelocity < -0.25;
			const commit =
				!reversing &&
				(prevState.willCommit ||
					(prevState.dx > 40 && Math.max(session.recentVelocity, avgVelocity) > 0.42));
			if (commit) {
				options.onCommit(prevState);
				return;
			}
		}
		options.onCancel?.(prevState);
	};

	const onTouchStart = (event: TouchEvent) => {
		if (!options.isEnabled() || event.touches.length !== 1) {
			cancelDrag(true, true);
			return;
		}
		const target = elementFromEventTarget(event.target);
		if (target?.closest(BACK_EXCLUDED_SELECTOR)) return;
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
			anchorY: computeAnchorY(touch.clientY),
			target: event.target,
			mode: 'pending'
		};
	};

	const onTouchMove = (event: TouchEvent) => {
		if (!drag || drag.source !== 'touch') return;
		if (event.touches.length !== 1) {
			cancelDrag(true, true);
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
		if (updateSample(drag, touch.clientX, touch.clientY, performance.now())) {
			if (event.cancelable) event.preventDefault();
			event.stopPropagation();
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

	const onPointerDown = (event: PointerEvent) => {
		if (event.pointerType === 'touch') return;
		if (!event.isPrimary || event.button !== 0 || !options.isEnabled()) return;
		if (event.pointerType === 'mouse' && window.innerWidth >= 1024) return;
		const target = elementFromEventTarget(event.target);
		if (target?.closest(`${BACK_EXCLUDED_SELECTOR}, pre, table`)) return;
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
			anchorY: computeAnchorY(event.clientY),
			target: event.target,
			mode: 'pending'
		};
	};

	const onPointerMove = (event: PointerEvent) => {
		if (!drag || drag.source !== 'pointer' || event.pointerId !== drag.id) return;
		const wasPending = drag.mode === 'pending';
		if (updateSample(drag, event.clientX, event.clientY, performance.now())) {
			if (wasPending) {
				try {
					container.setPointerCapture?.(event.pointerId);
				} catch {}
			}
			event.preventDefault();
			event.stopPropagation();
		}
	};

	const onPointerUp = (event: PointerEvent) => {
		if (drag?.source === 'pointer' && event.pointerId === drag.id) finishDrag(true);
	};

	const onPointerCancel = (event: PointerEvent) => {
		if (drag?.source === 'pointer' && event.pointerId === drag.id) finishDrag(false);
	};

	const onWheel = (event: WheelEvent) => {
		if (!options.isEnabled() || event.defaultPrevented || event.ctrlKey || event.metaKey || drag) return;

		// Fast path for vertical scrolling: avoid DOM queries / forced layout on every trackpad frame.
		const rawX = event.deltaX;
		const rawY = event.deltaY;
		if (event.deltaMode === 0) {
			if (Math.abs(rawX) < 0.5 && Math.abs(rawY) < 0.5) return;
			if (Math.abs(rawX) <= Math.abs(rawY) * WHEEL_AXIS_RATIO) {
				if (wheel) {
					if (event.cancelable) event.preventDefault();
					event.stopPropagation();
					return;
				}
				if (Math.abs(rawY) > 0.5) lastVerticalWheelAt = performance.now();
				return;
			}
			// Rightward swipe on macOS/trackpad produces deltaX < 0.
			if (!wheel && rawX > 0) return;
		}

		const target = elementFromEventTarget(event.target);
		if (target?.closest(BACK_EXCLUDED_SELECTOR)) return;

		const width = container.clientWidth || window.innerWidth;
		const deltaX = normalizeWheelDelta(rawX, event.deltaMode, width);
		const deltaY = normalizeWheelDelta(rawY, event.deltaMode, width);
		const now = performance.now();

		if (Math.abs(deltaX) < 0.5 && Math.abs(deltaY) < 0.5) return;

		if (Math.abs(deltaX) <= Math.abs(deltaY) * WHEEL_AXIS_RATIO) {
			if (wheel) {
				if (event.cancelable) event.preventDefault();
				event.stopPropagation();
				return;
			}
			if (Math.abs(deltaY) > 0.5) lastVerticalWheelAt = now;
			return;
		}

		// Rightward swipe on macOS/trackpad produces deltaX < 0.
		if (!wheel && deltaX > 0) return;

		if (!wheel && canAncestorScrollHorizontally(event.target, container, deltaX)) {
			lastInnerHorizontalAt = now;
			return;
		}
		if (!wheel && now - lastInnerHorizontalAt < INNER_SCROLL_GUARD_MS) {
			lastInnerHorizontalAt = now;
			if (event.cancelable) event.preventDefault();
			return;
		}
		if (!wheel && now - lastVerticalWheelAt < VERTICAL_WHEEL_GUARD_MS) {
			return;
		}

		if (event.cancelable) event.preventDefault();
		event.stopPropagation();

		if (!wheel) {
			const dx = Math.max(0, -deltaX);
			wheel = {
				dx,
				width,
				anchorY: computeAnchorY(event.clientY),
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
			wheel.dx = Math.max(0, Math.min(width, wheel.dx - deltaX));
			wheel.width = width;
			if (wheel.idleTimer) clearTimeout(wheel.idleTimer);
		}

		const progress = backProgressForDx(wheel.dx, width, true);
		const willCommit = wheel.dx >= backCommitThreshold(width, true);
		emit({
			active: true,
			progress,
			dx: wheel.dx,
			anchorY: wheel.anchorY,
			willCommit,
			width
		});

		wheel.idleTimer = setTimeout(settleWheelOnRelease, WHEEL_RELEASE_MS);
	};

	const onClickCapture = (event: MouseEvent) => {
		if (performance.now() < suppressClickUntil) {
			event.preventDefault();
			event.stopPropagation();
		}
	};

	container.addEventListener('touchstart', onTouchStart, { passive: true });
	container.addEventListener('touchmove', onTouchMove, { passive: false });
	container.addEventListener('touchend', onTouchEnd, { passive: true });
	container.addEventListener('touchcancel', onTouchCancel, { passive: true });
	container.addEventListener('pointerdown', onPointerDown);
	container.addEventListener('pointermove', onPointerMove);
	container.addEventListener('pointerup', onPointerUp);
	container.addEventListener('pointercancel', onPointerCancel);
	container.addEventListener('wheel', onWheel, { passive: false });
	container.addEventListener('click', onClickCapture, true);

	return () => {
		cancelDrag(true, false);
		cancelWheel(false);
		container.removeEventListener('touchstart', onTouchStart);
		container.removeEventListener('touchmove', onTouchMove);
		container.removeEventListener('touchend', onTouchEnd);
		container.removeEventListener('touchcancel', onTouchCancel);
		container.removeEventListener('pointerdown', onPointerDown);
		container.removeEventListener('pointermove', onPointerMove);
		container.removeEventListener('pointerup', onPointerUp);
		container.removeEventListener('pointercancel', onPointerCancel);
		container.removeEventListener('wheel', onWheel);
		container.removeEventListener('click', onClickCapture, true);
	};
}

/**
 * Material 3 Expressive bottom-sheet drag-to-dismiss from ALL content (not just the drag handle).
 * Works across touch (Android/iOS/tablets) and mouse/pen, respects vertical scrolling inside
 * child containers when not at the top, suppresses stray clicks on buttons/rows after a drag,
 * applies subtle M3 Expressive upward rubber-band on the header/handle, and commits ONLY on finger up.
 */
export function attachBottomSheetDismiss(
	sheetEl: HTMLElement,
	options: BottomSheetDismissOptions
): () => void {
	let drag: {
		source: 'touch' | 'pointer';
		id: number;
		startX: number;
		startY: number;
		lastY: number;
		lastTime: number;
		recentVelocity: number;
		startTime: number;
		fromHandle: boolean;
		target: EventTarget | null;
		mode: 'pending' | 'active' | 'ignore';
	} | null = null;

	let lastState: BottomSheetState = IDLE_SHEET;
	let suppressClickUntil = 0;

	const emit = (state: BottomSheetState) => {
		lastState = state;
		options.onState(state);
	};

	const isExcludedTarget = (target: HTMLElement | null): boolean => {
		if (!target) return false;
		if (target.closest(SHEET_EXCLUDED_SELECTOR)) return true;
		// Allow dragging on buttons/links/cards, but keep focused text inputs editable.
		if (target instanceof HTMLInputElement && document.activeElement === target) return true;
		return false;
	};

	const sheetHeight = () => sheetEl.getBoundingClientRect().height || window.innerHeight * 0.72;

	const stopWindowPointerListeners = () => {
		window.removeEventListener('pointermove', onPointerMove);
		window.removeEventListener('pointerup', onPointerUp);
		window.removeEventListener('pointercancel', onPointerCancel);
	};

	const updateSample = (
		session: NonNullable<typeof drag>,
		clientX: number,
		clientY: number,
		now: number
	): boolean => {
		const dx = clientX - session.startX;
		const dy = clientY - session.startY;

		if (session.mode === 'pending') {
			if (Math.abs(dx) > CROSS_LOCK_PX && Math.abs(dx) > Math.abs(dy) * AXIS_RATIO) {
				session.mode = 'ignore';
				return false;
			}
			if (Math.abs(dy) < LOCK_PX || Math.abs(dy) < Math.abs(dx) * AXIS_RATIO) {
				return false;
			}
			if (dy < 0) {
				// Upward pull: only rubber-band when grabbing the handle/header; otherwise let body scroll down.
				if (!session.fromHandle) {
					session.mode = 'ignore';
					return false;
				}
			} else if (!session.fromHandle) {
				// Downward pull from content: only hijack when every scrollable ancestor is at scrollTop === 0.
				if (canAncestorScrollVertically(session.target, sheetEl, -dy)) {
					session.mode = 'ignore';
					return false;
				}
			}
			session.mode = 'active';
			session.lastY = clientY;
			session.lastTime = now;
		}

		if (session.mode !== 'active') return false;

		const dt = now - session.lastTime;
		if (dt > 0) {
			const instant = (clientY - session.lastY) / dt;
			session.recentVelocity = session.recentVelocity === 0 ? instant : session.recentVelocity * 0.55 + instant * 0.45;
			session.lastY = clientY;
			session.lastTime = now;
		}

		const height = sheetHeight();
		const offsetY = dy >= 0 ? dy : rubberBand(dy, 22, 0.35);
		const progress = Math.max(0, Math.min(1, offsetY / Math.max(1, height)));
		const willDismiss = offsetY > height * 0.24;
		emit({ dragging: true, offsetY, progress, willDismiss });
		return true;
	};

	const finishDrag = (commitEligible: boolean) => {
		if (!drag) return;
		const session = drag;
		const prevState = lastState;
		drag = null;
		if (session.source === 'pointer') stopWindowPointerListeners();
		if (session.mode !== 'active') return;

		suppressClickUntil = performance.now() + CLICK_SUPPRESS_MS;
		emit(IDLE_SHEET);

		if (commitEligible && prevState.offsetY > 0) {
			const elapsed = Math.max(1, performance.now() - session.startTime);
			const avgVelocity = prevState.offsetY / elapsed;
			const reversingUp = session.recentVelocity < -0.25;
			const dismiss =
				!reversingUp &&
				(prevState.willDismiss ||
					(prevState.offsetY > 44 && Math.max(session.recentVelocity, avgVelocity) > 0.5));
			if (dismiss) {
				options.onDismiss(prevState);
				return;
			}
		}
		options.onCancel?.(prevState);
	};

	const onTouchStart = (event: TouchEvent) => {
		if (!options.isEnabled() || event.touches.length !== 1) {
			if (drag?.source === 'touch') finishDrag(false);
			return;
		}
		const target = elementFromEventTarget(event.target);
		if (isExcludedTarget(target)) return;
		const touch = event.touches[0];
		const now = performance.now();
		const fromHandle = Boolean(options.handleSelector && target?.closest(options.handleSelector));
		drag = {
			source: 'touch',
			id: touch.identifier,
			startX: touch.clientX,
			startY: touch.clientY,
			lastY: touch.clientY,
			lastTime: now,
			recentVelocity: 0,
			startTime: now,
			fromHandle,
			target: event.target,
			mode: 'pending'
		};
	};

	const onTouchMove = (event: TouchEvent) => {
		if (!drag || drag.source !== 'touch') return;
		if (event.touches.length !== 1) {
			finishDrag(false);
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
		if (updateSample(drag, touch.clientX, touch.clientY, performance.now())) {
			if (event.cancelable) event.preventDefault();
			event.stopPropagation();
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

	const onPointerDown = (event: PointerEvent) => {
		if (event.pointerType === 'touch') return;
		if (!event.isPrimary || event.button !== 0 || !options.isEnabled()) return;
		const mouseMax = options.mouseMaxWidth ?? 768;
		if (event.pointerType === 'mouse' && window.innerWidth >= mouseMax) return;
		const target = elementFromEventTarget(event.target);
		if (isExcludedTarget(target)) return;
		const fromHandle = Boolean(options.handleSelector && target?.closest(options.handleSelector));
		const now = performance.now();
		drag = {
			source: 'pointer',
			id: event.pointerId,
			startX: event.clientX,
			startY: event.clientY,
			lastY: event.clientY,
			lastTime: now,
			recentVelocity: 0,
			startTime: now,
			fromHandle,
			target: event.target,
			mode: 'pending'
		};
		window.addEventListener('pointermove', onPointerMove, { passive: false });
		window.addEventListener('pointerup', onPointerUp);
		window.addEventListener('pointercancel', onPointerCancel);
	};

	const onPointerMove = (event: PointerEvent) => {
		if (!drag || drag.source !== 'pointer' || event.pointerId !== drag.id) return;
		if (updateSample(drag, event.clientX, event.clientY, performance.now())) {
			if (event.cancelable) event.preventDefault();
		}
	};

	const onPointerUp = (event: PointerEvent) => {
		if (drag?.source === 'pointer' && event.pointerId === drag.id) finishDrag(true);
	};

	const onPointerCancel = (event: PointerEvent) => {
		if (drag?.source === 'pointer' && event.pointerId === drag.id) finishDrag(false);
	};

	const onClickCapture = (event: MouseEvent) => {
		if (performance.now() < suppressClickUntil) {
			event.preventDefault();
			event.stopPropagation();
		}
	};

	sheetEl.addEventListener('touchstart', onTouchStart, { passive: true });
	sheetEl.addEventListener('touchmove', onTouchMove, { passive: false });
	sheetEl.addEventListener('touchend', onTouchEnd, { passive: true });
	sheetEl.addEventListener('touchcancel', onTouchCancel, { passive: true });
	sheetEl.addEventListener('pointerdown', onPointerDown);
	sheetEl.addEventListener('click', onClickCapture, true);

	return () => {
		if (drag?.source === 'pointer') stopWindowPointerListeners();
		drag = null;
		emit(IDLE_SHEET);
		sheetEl.removeEventListener('touchstart', onTouchStart);
		sheetEl.removeEventListener('touchmove', onTouchMove);
		sheetEl.removeEventListener('touchend', onTouchEnd);
		sheetEl.removeEventListener('touchcancel', onTouchCancel);
		sheetEl.removeEventListener('pointerdown', onPointerDown);
		sheetEl.removeEventListener('click', onClickCapture, true);
	};
}
