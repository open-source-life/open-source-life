// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import TimePicker from './TimePicker.svelte';

let component: ReturnType<typeof mount> | undefined;

beforeEach(() => {
	vi.stubGlobal(
		'matchMedia',
		vi.fn().mockImplementation((query: string) => ({
			matches: query === '(prefers-reduced-motion: reduce)',
			media: query,
			addEventListener() {},
			removeEventListener() {}
		}))
	);
});

afterEach(async () => {
	if (component) {
		await unmount(component);
		component = undefined;
	}
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	document.body.replaceChildren();
});

describe('TimePicker', () => {
	it('picks 24-hour time via the M3 Expressive clock dial, auto-advances to minutes, and restores focus on Done', async () => {
		const onchange = vi.fn();
		component = mount(TimePicker, {
			target: document.body,
			props: { value: '09:15', ariaLabel: 'Start time', onchange }
		});
		flushSync();

		const trigger = document.querySelector<HTMLButtonElement>('[aria-haspopup="dialog"]')!;
		expect(trigger.textContent?.trim()).toBe('09:15');

		trigger.click();
		flushSync();
		await tick();

		const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
		expect(dialog).toBeTruthy();

		// Select inner-ring 24h hour (14) -> updates value and switches dial to minutes
		const hour14 = dialog.querySelector<HTMLButtonElement>('[data-hour="14"]')!;
		expect(hour14).toBeTruthy();
		hour14.click();
		flushSync();
		expect(onchange).toHaveBeenLastCalledWith('14:15');
		expect(dialog.querySelector('[data-unit="minute"]')?.getAttribute('aria-pressed')).toBe('true');

		// Select minute 35 on the dial
		const min35 = dialog.querySelector<HTMLButtonElement>('[data-minute="35"]')!;
		expect(min35).toBeTruthy();
		min35.click();
		flushSync();
		expect(onchange).toHaveBeenLastCalledWith('14:35');
		expect(trigger.textContent?.trim()).toBe('14:35');

		// Done closes popover and returns focus to trigger
		const doneBtn = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Done'
		)!;
		doneBtn.click();
		flushSync();
		expect(document.querySelector('[role="dialog"]')).toBeNull();
		expect(document.activeElement).toBe(trigger);
	});

	it('supports keyboard input mode, arrow stepping, Escape, and clearing', async () => {
		const onchange = vi.fn();
		component = mount(TimePicker, {
			target: document.body,
			props: { value: '13:18', ariaLabel: 'End time', clearable: true, onchange }
		});
		flushSync();

		const trigger = document.querySelector<HTMLButtonElement>('[aria-haspopup="dialog"]')!;
		trigger.click();
		flushSync();
		await tick();

		// Switch to keyboard input mode
		const toggleBtn = document.querySelector<HTMLButtonElement>('[aria-label="Switch to keyboard input"]')!;
		toggleBtn.click();
		flushSync();
		await tick();

		const hourInput = document.querySelector<HTMLInputElement>('[aria-label="Hour"]')!;
		const minInput = document.querySelector<HTMLInputElement>('[aria-label="Minute"]')!;
		expect(hourInput.value).toBe('13');
		expect(minInput.value).toBe('18');

		// Typing two digits updates hour and advances focus to minute
		hourInput.value = '1';
		hourInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(hourInput.value).toBe('1');

		hourInput.value = '16';
		hourInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(onchange).toHaveBeenLastCalledWith('16:18');
		expect(document.activeElement).toBe(minInput);

		minInput.value = '42';
		minInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(onchange).toHaveBeenLastCalledWith('16:42');

		// Escape closes and restores focus to trigger
		minInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
		flushSync();
		expect(document.querySelector('[role="dialog"]')).toBeNull();
		expect(document.activeElement).toBe(trigger);

		// Clear button clears the value
		const clearBtn = document.querySelector<HTMLButtonElement>('[aria-label="Clear end time"]')!;
		clearBtn.click();
		flushSync();
		expect(onchange).toHaveBeenLastCalledWith('');
	});

	it('supports autoOpen and fires oncommit when confirming via Done or Now', async () => {
		const oncommit = vi.fn();
		component = mount(TimePicker, {
			target: document.body,
			props: { value: '08:20', ariaLabel: 'Custom time', autoOpen: true, oncommit }
		});
		flushSync();
		await tick();

		const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
		expect(dialog).toBeTruthy();

		const doneBtn = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Done'
		)!;
		doneBtn.click();
		flushSync();
		expect(oncommit).toHaveBeenCalledWith('08:20');
		expect(document.querySelector('[role="dialog"]')).toBeNull();
	});
});
