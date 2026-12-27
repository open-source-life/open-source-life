// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { appKeyHandler, blurFocusedInput, commandKey, panelFocus, popoverKeyboard } from './keyboard';

const cleanup: Array<() => void> = [];
afterEach(() => { cleanup.splice(0).reverse().forEach((fn) => fn()); document.body.replaceChildren(); });
function key(target: EventTarget, value: string, options: KeyboardEventInit = {}) {
	const event = new KeyboardEvent('keydown', { key: value, bubbles: true, cancelable: true, ...options });
	target.dispatchEvent(event); return event;
}

describe('application keyboard routing', () => {
	it('handles exact shortcuts once, leaving editing shortcuts, IME and handled events alone', () => {
		const actions = { search: vi.fn(), escape: vi.fn(() => true) };
		const handler = appKeyHandler(actions);
		window.addEventListener('keydown', handler); cleanup.push(() => window.removeEventListener('keydown', handler));
		key(window, 'k', { metaKey: true });
		key(window, 'k', { metaKey: true, repeat: true });
		key(window, 'k', { metaKey: true, shiftKey: true });
		key(window, 'k', { metaKey: true, isComposing: true });
		const handled = new KeyboardEvent('keydown', { key: 'k', metaKey: true, cancelable: true });
		handled.preventDefault(); window.dispatchEvent(handled);
		expect(actions.search).toHaveBeenCalledTimes(1);
		expect(key(window, 'j', { ctrlKey: true }).defaultPrevented).toBe(false);
		expect(key(window, 'c', { metaKey: true }).defaultPrevented).toBe(false);
		key(window, 'Escape'); key(window, 'Escape', { repeat: true }); key(window, 'Escape', { isComposing: true });
		expect(actions.escape).toHaveBeenCalledTimes(1);
		expect(commandKey(new KeyboardEvent('keydown', { key: 's', metaKey: true, keyCode: 229 }), 's')).toBe(false);
	});
	it('blurs native and rich-text inputs before dismissing panels, preserving their values', () => {
		document.body.innerHTML = '<input value="draft"><div contenteditable="true" tabindex="0">Draft body</div><button>Close</button>';
		const close = vi.fn(() => true);
		const handler = appKeyHandler({ search: vi.fn(), escape: () => blurFocusedInput() || close() });
		window.addEventListener('keydown', handler); cleanup.push(() => window.removeEventListener('keydown', handler));
		for (const input of document.querySelectorAll<HTMLElement>('input, [contenteditable]')) {
			input.focus(); key(input, 'Escape'); expect(document.activeElement).not.toBe(input);
		}
		expect(document.querySelector('input')!.value).toBe('draft'); expect(close).not.toHaveBeenCalled();
		key(window, 'Escape'); expect(close).toHaveBeenCalledTimes(1);
	});
	it('dismisses only the top popup and restores focus without closing the containing panel', async () => {
		document.body.innerHTML = '<button id="opener">Open</button><div id="outer"><button id="nested">Nested</button><div id="inner"><button>Cancel</button></div></div>';
		const opener = document.querySelector<HTMLButtonElement>('#opener')!;
		const nested = document.querySelector<HTMLButtonElement>('#nested')!;
		const outer = document.querySelector<HTMLElement>('#outer')!;
		const inner = document.querySelector<HTMLElement>('#inner')!;
		const closeOuter = vi.fn(); const closeInner = vi.fn(); const pageEscape = vi.fn();
		const first = popoverKeyboard(outer, { dismiss: closeOuter, trigger: () => opener }); cleanup.push(first.destroy);
		const second = popoverKeyboard(inner, { dismiss: closeInner, trigger: () => nested }); cleanup.push(second.destroy);
		window.addEventListener('keydown', pageEscape); cleanup.push(() => window.removeEventListener('keydown', pageEscape));
		await Promise.resolve();
		key(document.activeElement!, 'Escape', { isComposing: true }); expect(closeInner).not.toHaveBeenCalled();
		pageEscape.mockClear();
		key(document.activeElement!, 'Escape');
		expect(closeInner).toHaveBeenCalledTimes(1); expect(closeOuter).not.toHaveBeenCalled();
		expect(document.activeElement).toBe(nested); expect(pageEscape).not.toHaveBeenCalled();
		key(nested, 'Escape', { repeat: true }); expect(closeOuter).not.toHaveBeenCalled();
	});
	it('supports menu arrows, boundaries, type-ahead and Tab without trapping focus', async () => {
		document.body.innerHTML = '<button id="opener">Open</button><div role="menu"><button role="menuitem">Copy</button><button role="menuitem" disabled>Disabled</button><button role="menuitem">Delete</button><button role="menuitem">Rename</button></div>';
		const opener = document.querySelector<HTMLButtonElement>('#opener')!;
		const menu = document.querySelector<HTMLElement>('[role="menu"]')!;
		const close = vi.fn(); const action = popoverKeyboard(menu, { dismiss: close, trigger: () => opener, menu: true });
		cleanup.push(action.destroy); await Promise.resolve();
		expect(document.activeElement?.textContent).toBe('Copy');
		menu.dispatchEvent(new FocusEvent('focusout', { relatedTarget: menu.querySelectorAll('button')[2] }));
		await Promise.resolve(); expect(close).not.toHaveBeenCalled();
		key(document.activeElement!, 'ArrowDown'); expect(document.activeElement?.textContent).toBe('Delete');
		key(document.activeElement!, 'End'); expect(document.activeElement?.textContent).toBe('Rename');
		key(document.activeElement!, 'ArrowDown'); expect(document.activeElement?.textContent).toBe('Copy');
		key(document.activeElement!, 'r'); expect(document.activeElement?.textContent).toBe('Rename');
		expect(key(document.activeElement!, 'Tab').defaultPrevented).toBe(false);
		expect(document.activeElement).toBe(opener); expect(close).toHaveBeenCalledTimes(1);
	});
	it('keeps popup open on WebKit-style null relatedTarget focusout while dismissing on focus outside', async () => {
		document.body.innerHTML = '<button id="opener">Open</button><div role="menu"><button role="menuitem">New note</button><button role="menuitem">New issue</button></div><button id="outside">Outside</button>';
		const opener = document.querySelector<HTMLButtonElement>('#opener')!;
		const menu = document.querySelector<HTMLElement>('[role="menu"]')!;
		const outside = document.querySelector<HTMLButtonElement>('#outside')!;
		const close = vi.fn();
		const action = popoverKeyboard(menu, { dismiss: close, trigger: () => opener, menu: true });
		cleanup.push(action.destroy);
		await Promise.resolve();

		// Simulate WebKit mousedown on a button inside the menu: focusout fires with relatedTarget=null and activeElement=body.
		(document.activeElement as HTMLElement)?.blur();
		menu.dispatchEvent(new FocusEvent('focusout', { relatedTarget: null }));
		await Promise.resolve();
		expect(close).not.toHaveBeenCalled();

		// Moving focus to an element outside the popup dismisses immediately.
		menu.dispatchEvent(new FocusEvent('focusout', { relatedTarget: outside }));
		expect(close).toHaveBeenCalledTimes(1);
	});
	it('returns focus after closing a panel without stealing focus from another input', async () => {
		document.body.innerHTML = '<button id="open">Open</button><aside><button>Close</button></aside><input>';
		const opener = document.querySelector<HTMLButtonElement>('#open')!;
		const panel = document.querySelector('aside')!; opener.focus();
		const action = panelFocus(panel); expect(panel.contains(document.activeElement)).toBe(true);
		action.destroy(); panel.remove(); await Promise.resolve(); expect(document.activeElement).toBe(opener);
		document.body.append(panel); const again = panelFocus(panel);
		const input = document.querySelector('input')!; input.focus(); again.destroy(); panel.remove();
		await Promise.resolve(); expect(document.activeElement).toBe(input);
	});
});
