// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { desktopWindowDrag } from './window-drag';

describe('desktopWindowDrag', () => {
	let postMessage: ReturnType<typeof vi.fn>;
	let header: HTMLElement;
	let button: HTMLButtonElement;
	let title: HTMLHeadingElement;

	beforeEach(() => {
		postMessage = vi.fn();
		Object.defineProperty(window, 'webkit', {
			configurable: true,
			value: { messageHandlers: { external: { postMessage } } }
		});
		header = document.createElement('header');
		title = document.createElement('h2');
		title.textContent = 'Notes';
		button = document.createElement('button');
		button.textContent = 'Close';
		header.append(title, button);
		document.body.append(header);
	});

	afterEach(() => {
		header.remove();
		delete (window as unknown as { webkit?: unknown }).webkit;
	});

	it('posts wails:drag when dragging non-interactive header space and double-click zoom', () => {
		const action = desktopWindowDrag(header, { enabled: true });

		title.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }));
		window.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, buttons: 1 }));
		expect(postMessage).toHaveBeenCalledWith('wails:drag');

		title.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, button: 0 }));
		expect(postMessage).toHaveBeenCalledWith('wails:drag:doubleclick');

		action.destroy();
	});

	it('ignores interactive controls inside the header', () => {
		const action = desktopWindowDrag(header, { enabled: true });

		button.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }));
		window.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, buttons: 1 }));
		button.dispatchEvent(new MouseEvent('dblclick', { bubbles: true, button: 0 }));

		expect(postMessage).not.toHaveBeenCalled();
		action.destroy();
	});

	it('respects the isActive predicate and cleans up on destroy', () => {
		let isMobileOverlay = false;
		const action = desktopWindowDrag(header, {
			enabled: true,
			isActive: () => isMobileOverlay
		});

		header.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }));
		window.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, buttons: 1 }));
		expect(postMessage).not.toHaveBeenCalled();

		isMobileOverlay = true;
		header.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }));
		window.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, buttons: 1 }));
		expect(postMessage).toHaveBeenCalledTimes(1);

		action.destroy();
		header.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }));
		window.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, buttons: 1 }));
		expect(postMessage).toHaveBeenCalledTimes(1);
	});
});
