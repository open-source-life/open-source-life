// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import DateCalendar from './DateCalendar.svelte';
import DatePicker from './DatePicker.svelte';

let component: ReturnType<typeof mount> | undefined;
afterEach(async () => { if (component) await unmount(component); component = undefined; document.body.replaceChildren(); });
async function press(key: string, options: KeyboardEventInit = {}) {
	document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...options }));
	flushSync(); await tick();
}

describe('calendar keyboard navigation', () => {
	it('keeps focus across month boundaries and clamps PageDown without selecting a date', async () => {
		const select = vi.fn();
		component = mount(DateCalendar, { target: document.body, props: { value: '2026-01-31', onselect: select } }); flushSync();
		const selected = document.querySelector<HTMLButtonElement>('[data-iso="2026-01-31"]')!; selected.focus();
		expect(document.querySelectorAll('.dc-day[tabindex="0"]')).toHaveLength(1);
		await press('PageDown'); expect(document.activeElement?.getAttribute('data-iso')).toBe('2026-02-28');
		await press('ArrowRight'); expect(document.activeElement?.getAttribute('data-iso')).toBe('2026-03-01');
		await press('Home'); expect(document.activeElement?.getAttribute('data-iso')).toBe('2026-02-23');
		await press('End'); expect(document.activeElement?.getAttribute('data-iso')).toBe('2026-03-01');
		await press('PageDown', { shiftKey: true }); expect(document.activeElement?.getAttribute('data-iso')).toBe('2027-03-01');
		expect(document.querySelectorAll('.dc-day[tabindex="0"]')).toHaveLength(1); expect(select).not.toHaveBeenCalled();
		(document.activeElement as HTMLButtonElement).click(); expect(select).toHaveBeenCalledWith('2027-03-01');
	});
	it('leaves composition and modified arrows untouched', async () => {
		component = mount(DateCalendar, { target: document.body, props: { value: '2026-11-25', onselect: vi.fn() } }); flushSync();
		const selected = document.querySelector<HTMLButtonElement>('[data-iso="2026-11-25"]')!; selected.focus();
		await press('ArrowRight', { isComposing: true }); await press('ArrowRight', { metaKey: true });
		expect(document.activeElement).toBe(selected);
	});
	it('keeps a date popup open across keyboard navigation and restores its trigger on Escape', async () => {
		component = mount(DatePicker, { target: document.body, props: { value: '2026-01-31' } }); flushSync();
		const trigger = document.querySelector<HTMLButtonElement>('[aria-haspopup="dialog"]')!;
		trigger.click(); flushSync(); await tick();
		expect(document.activeElement?.getAttribute('data-iso')).toBe('2026-01-31');
		await press('ArrowRight'); await tick();
		expect(document.activeElement?.getAttribute('data-iso')).toBe('2026-02-01');
		expect(document.querySelector('[role="dialog"]')).not.toBeNull();
		await press('Escape'); expect(document.querySelector('[role="dialog"]')).toBeNull();
		expect(document.activeElement).toBe(trigger);
	});
	it('selects any week across months and years in week mode', async () => {
		const select = vi.fn();
		component = mount(DateCalendar, { target: document.body, props: { mode: 'week', value: '2026-w52', onselect: select } }); flushSync();
		const selected = document.querySelector<HTMLButtonElement>('[data-week="2026-w52"]')!;
		expect(selected).not.toBeNull();
		expect(selected.classList.contains('is-selected')).toBe(true);
		expect(document.querySelectorAll('.dc-week[tabindex="0"]')).toHaveLength(1);

		// Keyboard navigation crosses month/year boundary cleanly
		selected.focus();
		await press('ArrowDown');
		expect(document.activeElement?.getAttribute('data-week')).toBe('2026-w53');
		await press('ArrowDown');
		expect(document.activeElement?.getAttribute('data-week')).toBe('2027-w01');
		expect(select).not.toHaveBeenCalled();

		// Switch to month view -> year view -> pick another year -> month -> arbitrary week
		document.querySelector<HTMLButtonElement>('.dc-title')!.click(); flushSync();
		document.querySelector<HTMLButtonElement>('.dc-title')!.click(); flushSync();
		const year2024 = [...document.querySelectorAll<HTMLButtonElement>('.dc-cell-lg')].find((b) => b.textContent?.trim() === '2024')!;
		expect(year2024).not.toBeUndefined();
		year2024.click(); flushSync();
		const mar = [...document.querySelectorAll<HTMLButtonElement>('.dc-cell-lg')].find((b) => b.textContent?.trim() === 'Mar')!;
		mar.click(); flushSync();
		const targetWeek = document.querySelector<HTMLButtonElement>('[data-week="2024-w10"]')!;
		expect(targetWeek).not.toBeNull();
		targetWeek.click();
		expect(select).toHaveBeenCalledWith('2024-w10');
	});
});
