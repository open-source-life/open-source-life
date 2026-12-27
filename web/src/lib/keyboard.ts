/** Shared keyboard rules. Native editing and IME composition always get first refusal. */
export function canHandleKey(event: KeyboardEvent): boolean {
	return !event.defaultPrevented && !event.isComposing && event.keyCode !== 229;
}

export function commandKey(event: KeyboardEvent, key: string): boolean {
	return canHandleKey(event) && (event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey
		&& event.key.toLowerCase() === key;
}

export function plainKey(event: KeyboardEvent, key: string): boolean {
	return canHandleKey(event) && !event.metaKey && !event.ctrlKey && !event.altKey && !event.shiftKey
		&& event.key === key;
}

export function consumeKey(event: KeyboardEvent) {
	event.preventDefault();
	event.stopImmediatePropagation();
}

export function blurFocusedInput(): boolean {
	const active = document.activeElement;
	if (!(active instanceof HTMLElement) || !active.matches('input, textarea, select, [contenteditable]:not([contenteditable="false"])')
		&& !active.closest('.cm-editor')) return false;
	active.blur();
	return true;
}

export function appKeyHandler(actions: { search: () => void; escape: () => boolean }) {
	return (event: KeyboardEvent) => {
		if (commandKey(event, 'k')) {
			consumeKey(event);
			if (!event.repeat) actions.search();
		} else if (plainKey(event, 'Escape')) {
			// Holding Escape must not cascade through multiple layers.
			if (event.repeat || actions.escape()) consumeKey(event);
		}
	};
}

type PopoverOptions = {
	dismiss: () => void;
	trigger?: () => HTMLElement | undefined;
	menu?: boolean;
	initialFocus?: 'first' | 'last';
};
type Layer = { node: HTMLElement; options: PopoverOptions };
const layers: Layer[] = [];

function escapePopover(event: KeyboardEvent) {
	if (!plainKey(event, 'Escape')) return;
	const top = layers.at(-1);
	if (!top) return;
	consumeKey(event);
	if (event.repeat) return;
	top.options.dismiss();
	top.options.trigger?.()?.focus({ preventScroll: true });
}

/** One Escape owner, focus restoration, and native-style menu navigation for every popup. */
export function popoverKeyboard(node: HTMLElement, options: PopoverOptions) {
	const layer = { node, options };
	layers.push(layer);
	if (layers.length === 1) window.addEventListener('keydown', escapePopover, true);
	const items = () => Array.from(node.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not(:disabled)'));
	let prefix = '';
	let lastTyped = 0;
	let alive = true;
	queueMicrotask(() => {
		if (!alive || !node.isConnected) return;
		const first = (layer.options.initialFocus === 'last' ? items().at(-1) : null) ?? node.querySelector<HTMLElement>(
			'input:not(:disabled), [role="menuitem"].is-selected:not(:disabled), .dc-day[tabindex="0"], .dc-week[tabindex="0"]'
		) ?? items()[0] ?? node.querySelector<HTMLElement>('button:not(:disabled)');
		// Scroll long menus to the focused choice, keeping dialogs in place.
		first?.focus({ preventScroll: !layer.options.menu });
	});
	function keydown(event: KeyboardEvent) {
		if (!layer.options.menu || !canHandleKey(event) || event.metaKey || event.ctrlKey || event.altKey) return;
		if (event.key === 'Tab') {
			// Restore the trigger before the browser performs its normal Tab movement.
			// Svelte removes the popup on its next flush; skip it immediately in the tab order.
			node.inert = true;
			layer.options.dismiss();
			layer.options.trigger?.()?.focus({ preventScroll: true });
			return;
		}
		const buttons = items();
		if (!buttons.length) return;
		const index = buttons.indexOf(document.activeElement as HTMLButtonElement);
		let next: number;
		switch (event.key) {
			case 'ArrowDown': next = (index + 1) % buttons.length; break;
			case 'ArrowUp': next = index < 0 ? buttons.length - 1 : (index - 1 + buttons.length) % buttons.length; break;
			case 'Home': next = 0; break;
			case 'End': next = buttons.length - 1; break;
			default: {
				if (event.key.length !== 1 || event.key === ' ') return;
				const now = Date.now();
				prefix = now - lastTyped > 600 ? event.key.toLowerCase() : prefix + event.key.toLowerCase();
				lastTyped = now;
				const query = [...prefix].every((char) => char === prefix[0]) ? prefix[0] : prefix;
				next = buttons.findIndex((button, i) => i > index && button.textContent?.trim().toLowerCase().startsWith(query));
				if (next < 0) next = buttons.findIndex((button) => button.textContent?.trim().toLowerCase().startsWith(query));
				if (next < 0) return;
			}
		}
		consumeKey(event);
		buttons[next]?.focus();
	}
	function focusout(event: FocusEvent) {
		const next = event.relatedTarget;
		if (next instanceof Node && !node.contains(next) && next !== layer.options.trigger?.()) {
			layer.options.dismiss();
		}
	}
	node.addEventListener('keydown', keydown);
	node.addEventListener('focusout', focusout);
	return {
		update(next: PopoverOptions) { layer.options = next; },
		destroy() {
			alive = false;
			layers.splice(layers.indexOf(layer), 1);
			if (!layers.length) window.removeEventListener('keydown', escapePopover, true);
			node.removeEventListener('keydown', keydown);
			node.removeEventListener('focusout', focusout);
		}
	};
}

/** Nonmodal panels leave Tab free, then return focus when they close. */
export function panelFocus(node: HTMLElement) {
	const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
	const target =
		node.querySelector<HTMLElement>('[data-autofocus]:not(:disabled)') ??
		node.querySelector<HTMLElement>('button:not(:disabled)');
	target?.focus({ preventScroll: true });
	return { destroy() {
		if (!node.contains(document.activeElement) && document.activeElement !== document.body) return;
		queueMicrotask(() => {
			if (document.activeElement !== document.body && node.contains(document.activeElement) === false) return;
			const target = opener?.isConnected && opener !== document.body ? opener : document.getElementById('timeline-panel');
			target?.focus({ preventScroll: true });
		});
	} };
}
