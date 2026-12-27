// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import ActionMenu from './ActionMenu.svelte';

let component: ReturnType<typeof mount> | undefined;
afterEach(async () => { if (component) await unmount(component); component = undefined; document.body.replaceChildren(); });
async function press(target: EventTarget, key: string, options: KeyboardEventInit = {}) {
	target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...options }));
	flushSync(); await tick();
}
describe('action menu keyboard behavior', () => {
	it('opens with arrows, skips disabled items and restores the trigger on Escape', async () => {
		component = mount(ActionMenu, { target: document.body, props: { items: [
			{ id: 'copy', label: 'Copy', onclick: vi.fn() },
			{ id: 'edit', label: 'Edit', disabled: true, onclick: vi.fn() },
			{ id: 'delete', label: 'Delete', onclick: vi.fn() }
		] } }); flushSync();
		const trigger = document.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]')!; trigger.focus();
		await press(trigger, 'ArrowUp'); expect(document.activeElement?.textContent?.trim()).toBe('Delete');
		await press(document.activeElement!, 'ArrowUp'); expect(document.activeElement?.textContent?.trim()).toBe('Copy');
		await press(document.activeElement!, 'Escape');
		expect(document.querySelector('[role="menu"]')).toBeNull(); expect(document.activeElement).toBe(trigger);
		expect(trigger.getAttribute('aria-expanded')).toBe('false');
	});
	it('closes when Tab leaves the menu without cancelling native Tab navigation', async () => {
		component = mount(ActionMenu, { target: document.body, props: { items: [{ id: 'copy', label: 'Copy', onclick: vi.fn() }] } }); flushSync();
		const trigger = document.querySelector<HTMLButtonElement>('button')!; trigger.click(); flushSync(); await tick();
		const event = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
		document.activeElement!.dispatchEvent(event); flushSync();
		expect(document.querySelector('[role="menu"]')).toBeNull(); expect(event.defaultPrevented).toBe(false);
		expect(document.activeElement).toBe(trigger);
	});
});
