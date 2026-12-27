export interface PopoverPositionOptions {
	align?: 'left' | 'right';
	gap?: number;
	margin?: number;
	fallbackWidth: number;
	fallbackHeight: number;
	width?: number;
}

export function anchoredPopoverStyle(
	anchor: HTMLElement | undefined,
	popover: HTMLElement | undefined,
	options: PopoverPositionOptions
): string {
	if (!anchor || typeof window === 'undefined') return '';
	const rect = anchor.getBoundingClientRect();
	const margin = options.margin ?? 8;
	const gap = options.gap ?? 8;
	const width = Math.min(options.width ?? popover?.offsetWidth ?? options.fallbackWidth, window.innerWidth - margin * 2);
	const height = Math.min(popover?.offsetHeight || options.fallbackHeight, window.innerHeight - margin * 2);
	let left = options.align === 'right' ? rect.right - width : rect.left;
	left = Math.max(margin, Math.min(left, window.innerWidth - width - margin));
	const below = window.innerHeight - rect.bottom - margin;
	const above = rect.top - margin;
	const top = below >= height || below >= above
		? Math.max(margin, Math.min(rect.bottom + gap, window.innerHeight - height - margin))
		: Math.max(margin, rect.top - height - gap);
	return `top:${Math.round(top)}px;left:${Math.round(left)}px;${options.width === undefined ? '' : `width:${Math.round(width)}px;`}`;
}
