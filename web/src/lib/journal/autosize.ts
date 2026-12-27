function findScrollParent(node: HTMLElement): HTMLElement | null {
	let el = node.parentElement;
	while (el) {
		const ov = typeof window !== 'undefined' ? window.getComputedStyle(el).overflowY : '';
		if (ov === 'auto' || ov === 'scroll' || ov === 'overlay') return el;
		el = el.parentElement;
	}
	return null;
}

export function autosize(node: HTMLTextAreaElement, value?: string) {
	let lastWidth = node.clientWidth;
	let lastValue = value;
	let lastHeight = -1;
	let cachedScroller: HTMLElement | null | undefined = undefined;

	function getScroller(): HTMLElement | null {
		if (cachedScroller && cachedScroller.isConnected) return cachedScroller;
		cachedScroller = findScrollParent(node);
		return cachedScroller;
	}

	function resize(force = false) {
		if (!force && lastHeight > 0 && node.scrollHeight === lastHeight && node.clientHeight === lastHeight) {
			return;
		}
		const scroller = getScroller();
		const prevTop = scroller ? scroller.scrollTop : 0;
		node.style.height = 'auto';
		const next = node.scrollHeight;
		if (next > 0) {
			lastHeight = next;
			node.style.height = `${next}px`;
		}
		if (scroller && scroller.scrollTop !== prevTop) {
			scroller.scrollTop = prevTop;
		}
	}

	const onInput = () => {
		lastValue = node.value;
		resize(true);
	};
	const onResize = () => {
		const w = node.clientWidth;
		if (w !== lastWidth) {
			lastWidth = w;
			resize(true);
		}
	};

	node.addEventListener('input', onInput);
	if (typeof window !== 'undefined') {
		window.addEventListener('resize', onResize, { passive: true });
	}

	let ro: ResizeObserver | null = null;
	if (typeof ResizeObserver !== 'undefined') {
		ro = new ResizeObserver((entries) => {
			const w = entries[0]?.contentRect.width ?? node.clientWidth;
			if (Math.abs(w - lastWidth) >= 1) {
				lastWidth = w;
				resize(true);
			}
		});
		ro.observe(node);
	}

	resize(true);

	return {
		update(next?: string) {
			if (next === lastValue) return;
			lastValue = next;
			resize(true);
		},
		destroy() {
			node.removeEventListener('input', onInput);
			if (typeof window !== 'undefined') {
				window.removeEventListener('resize', onResize);
			}
			ro?.disconnect();
		}
	};
}
