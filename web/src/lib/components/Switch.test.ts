// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import Switch from './Switch.svelte';

let component: ReturnType<typeof mount> | undefined;

afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	document.body.replaceChildren();
});

describe('Material 3 Expressive Switch', () => {
	it('renders an accessible switch role, toggles state, and fires onchange', () => {
		const onchange = vi.fn();
		component = mount(Switch, {
			target: document.body,
			props: {
				checked: false,
				label: 'Include history',
				description: 'Keep revision metadata',
				onchange
			}
		});
		flushSync();

		const input = document.querySelector<HTMLInputElement>('input[role="switch"]')!;
		expect(input).not.toBeNull();
		expect(input.type).toBe('checkbox');
		expect(input.checked).toBe(false);
		expect(input.getAttribute('aria-checked')).toBe('false');
		expect(document.body.textContent).toContain('Include history');
		expect(document.body.textContent).toContain('Keep revision metadata');

		input.click();
		flushSync();

		expect(input.checked).toBe(true);
		expect(input.getAttribute('aria-checked')).toBe('true');
		expect(onchange).toHaveBeenCalledWith(true, expect.any(Event));
		expect(document.querySelector('.m3-switch-row.is-checked')).not.toBeNull();
	});

	it('respects disabled state and standalone mode', () => {
		const onchange = vi.fn();
		component = mount(Switch, {
			target: document.body,
			props: {
				checked: true,
				disabled: true,
				ariaLabel: 'Standalone switch',
				onchange
			}
		});
		flushSync();

		const row = document.querySelector('.m3-switch-row')!;
		expect(row.classList.contains('is-standalone')).toBe(true);
		expect(row.classList.contains('is-disabled')).toBe(true);

		const input = document.querySelector<HTMLInputElement>('input[role="switch"]')!;
		expect(input.disabled).toBe(true);
		expect(input.getAttribute('aria-label')).toBe('Standalone switch');
		input.click();
		flushSync();
		expect(onchange).not.toHaveBeenCalled();
	});
});
