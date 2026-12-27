const INTERACTIVE_SELECTOR =
	'button, a, input, select, textarea, [role="button"], .popover, .btn-group';

export interface DesktopWindowDragOptions {
	enabled: boolean;
	isActive?: () => boolean;
}

export function postWailsMessage(message: string): void {
	if (typeof window === 'undefined') return;
	const wk = (
		window as unknown as {
			webkit?: { messageHandlers?: { external?: { postMessage: (msg: string) => void } } };
		}
	).webkit;
	wk?.messageHandlers?.external?.postMessage(message);
}

export function isWindowDragTarget(target: EventTarget | null): boolean {
	if (!(target instanceof Element)) return false;
	return !target.closest(INTERACTIVE_SELECTOR);
}

/**
 * Svelte action that turns an empty titlebar/header region into a native
 * macOS Wails draggable window handle (drag to move, double-click to zoom).
 */
export function desktopWindowDrag(node: HTMLElement, initial: DesktopWindowDragOptions) {
	let options = initial;
	let canDragWindow = false;
	let attached = false;

	function active(): boolean {
		return options.enabled && (options.isActive ? options.isActive() : true);
	}

	function onMouseDown(e: MouseEvent) {
		if (!active() || e.button !== 0) return;
		if (!isWindowDragTarget(e.target)) return;
		canDragWindow = true;
	}

	function onDoubleClick(e: MouseEvent) {
		if (!active() || e.button !== 0) return;
		if (!isWindowDragTarget(e.target)) return;
		canDragWindow = false;
		postWailsMessage('wails:drag:doubleclick');
	}

	function onMouseMove(e: MouseEvent) {
		if (!canDragWindow) return;
		canDragWindow = false;
		if ((e.buttons & 1) === 1) {
			postWailsMessage('wails:drag');
		}
	}

	function cancelDrag() {
		canDragWindow = false;
	}

	function attach() {
		if (attached || typeof window === 'undefined') return;
		attached = true;
		node.addEventListener('mousedown', onMouseDown);
		node.addEventListener('dblclick', onDoubleClick);
		window.addEventListener('mousemove', onMouseMove);
		window.addEventListener('mouseup', cancelDrag);
		window.addEventListener('blur', cancelDrag);
	}

	function detach() {
		if (!attached || typeof window === 'undefined') return;
		attached = false;
		canDragWindow = false;
		node.removeEventListener('mousedown', onMouseDown);
		node.removeEventListener('dblclick', onDoubleClick);
		window.removeEventListener('mousemove', onMouseMove);
		window.removeEventListener('mouseup', cancelDrag);
		window.removeEventListener('blur', cancelDrag);
	}

	if (options.enabled) attach();

	return {
		update(next: DesktopWindowDragOptions) {
			options = next;
			if (options.enabled) attach();
			else detach();
		},
		destroy() {
			detach();
		}
	};
}
