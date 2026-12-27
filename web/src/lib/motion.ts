import type { TransitionConfig } from 'svelte/transition';

export type SpringPreset = 'fast' | 'default' | 'slow';

/**
 * Material 3 Expressive Spatial Spring parameters (damping ratio, stiffness, settle duration).
 * Spatial springs carry a subtle, tactile overshoot; effects (opacity/color) remain critically damped.
 */
export const M3_SPRINGS: Record<SpringPreset, { damping: number; stiffness: number; duration: number }> = {
	fast: { damping: 0.7, stiffness: 800, duration: 280 },
	default: { damping: 0.72, stiffness: 380, duration: 440 },
	slow: { damping: 0.76, stiffness: 200, duration: 580 }
};

export function prefersReducedMotion(): boolean {
	return typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
}

export function springEase(t: number, preset: SpringPreset = 'default'): number {
	if (t <= 0) return 0;
	if (t >= 1) return 1;
	const { damping, stiffness, duration } = M3_SPRINGS[preset];
	const w0 = Math.sqrt(stiffness);
	const wd = w0 * Math.sqrt(1 - damping * damping);
	const time = t * (duration / 1000);
	return 1 - Math.exp(-damping * w0 * time) * (Math.cos(wd * time) + ((damping * w0) / wd) * Math.sin(wd * time));
}

export function springEasing(preset: SpringPreset = 'default'): string {
	return `linear(${Array.from({ length: 37 }, (_, index) => {
		if (index === 0) return '0';
		if (index === 36) return '1';
		return springEase(index / 36, preset).toFixed(4);
	}).join(',')})`;
}

/**
 * Asymptotic rubber-band resistance for overscroll/edge tension.
 * Approaches `maxExtent` smoothly without ever hard-clamping abruptly.
 */
export function rubberBand(offset: number, maxExtent: number, factor = 0.42): number {
	if (offset === 0 || maxExtent <= 0) return 0;
	const abs = Math.abs(offset);
	const damped = (abs * factor * maxExtent) / (abs * factor + maxExtent);
	return Math.sign(offset) * damped;
}

export function springIn(node: Element, params: { duration?: number; y?: number; scale?: number; preset?: SpringPreset } = {}): TransitionConfig {
	const reduced = prefersReducedMotion();
	const preset = params.preset ?? 'default';
	const y = params.y ?? 8;
	const scale = params.scale ?? 0.98;
	return {
		duration: reduced ? 0 : (params.duration ?? M3_SPRINGS[preset].duration),
		easing: (t) => springEase(t, preset),
		css: (t) => `opacity: ${Math.min(1, t * 1.8)}; translate: 0 ${(1 - t) * y}px; scale: ${scale + (1 - scale) * t};`
	};
}

export function settleSpring(
	node: HTMLElement,
	keyframes: Keyframe[],
	durationOrPreset: number | SpringPreset = 'default'
): Promise<void> {
	if (prefersReducedMotion() || typeof node.animate !== 'function') return Promise.resolve();
	const preset: SpringPreset = typeof durationOrPreset === 'string' ? durationOrPreset : 'default';
	const duration = typeof durationOrPreset === 'number' ? durationOrPreset : M3_SPRINGS[preset].duration;
	const animation = node.animate(keyframes, { duration, easing: springEasing(preset) });
	return animation.finished.then(() => undefined).catch(() => undefined);
}
