interface PopoverLifecycleOptions {
	isOpen: () => boolean;
	anchor: () => HTMLElement | undefined;
	popover: () => HTMLElement | undefined;
	dismiss: () => void;
	reposition: () => void;
}

export function popoverLifecycle(options: PopoverLifecycleOptions): () => void {
	const onPointerDown = (event: PointerEvent) => {
		if (!options.isOpen()) return;
		const target = event.target as Node | null;
		if (target && !options.anchor()?.contains(target) && !options.popover()?.contains(target)) {
			options.dismiss();
		}
	};
	const onReposition = () => {
		if (options.isOpen()) options.reposition();
	};
	const onBlur = () => options.dismiss();

	window.addEventListener('pointerdown', onPointerDown, true);
	window.addEventListener('resize', onReposition, { passive: true });
	window.addEventListener('scroll', onReposition, { capture: true, passive: true });
	window.addEventListener('blur', onBlur);
	return () => {
		window.removeEventListener('pointerdown', onPointerDown, true);
		window.removeEventListener('resize', onReposition);
		window.removeEventListener('scroll', onReposition, true);
		window.removeEventListener('blur', onBlur);
	};
}
