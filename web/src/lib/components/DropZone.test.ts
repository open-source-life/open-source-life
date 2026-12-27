// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { mount, unmount, flushSync } from 'svelte';
import DropZone from './DropZone.svelte';

let component: ReturnType<typeof mount>;
afterEach(async () => {
	if (component) await unmount(component);
	document.body.replaceChildren();
});

function setup(props: Partial<Parameters<typeof DropZone>[1]> = {}) {
	const ondrop = vi.fn().mockResolvedValue(undefined);
	component = mount(DropZone, { target: document.body, props: { ondrop, ...props } });
	flushSync();
	return { ondrop, zone: document.querySelector('.dz-surface')! };
}

function transfer(files: File[] = [], text = '') {
	const data = new DataTransfer();
	for (const file of files) data.items.add(file);
	if (text) data.setData('text/plain', text);
	return data;
}

// happy-dom aliases DragEvent to Event, so supply its missing dataTransfer.
function drop(dataTransfer: DataTransfer) {
	const event = new Event('drop', { bubbles: true, cancelable: true });
	Object.defineProperty(event, 'dataTransfer', { value: dataTransfer });
	return event;
}

describe('shared drop area', () => {
	it('delivers a dropped file after asynchronous extraction', async () => {
		const { ondrop, zone } = setup();
		const dataTransfer = transfer([new File(['# Dropped note'], 'idea.md')]);
		zone.dispatchEvent(drop(dataTransfer));
		await vi.waitFor(() => expect(ondrop).toHaveBeenCalledOnce());
		expect(ondrop.mock.calls[0][0].entries[0].text).toBe('# Dropped note');
	});

	it('uses the same import path for chosen files and resets the picker', async () => {
		const { ondrop } = setup();
		const input = document.querySelector('input')!;
		Object.defineProperty(input, 'files', { value: [new File(['chosen'], 'note.txt')] });
		input.dispatchEvent(new Event('change', { bubbles: true }));
		await vi.waitFor(() => expect(ondrop).toHaveBeenCalledOnce());
		expect(ondrop.mock.calls[0][0].entries[0].text).toBe('chosen');
		expect(input.value).toBe('');
	});

	it('prevents native file paste synchronously and leaves ordinary editor text alone', async () => {
		const { ondrop, zone } = setup({ enablePaste: true });
		const plain = new ClipboardEvent('paste', { clipboardData: transfer([], 'ordinary text'), cancelable: true });
		zone.dispatchEvent(plain);
		expect(plain.defaultPrevented).toBe(false);
		const file = new ClipboardEvent('paste', {
			clipboardData: transfer([new File(['image bytes'], 'photo.png', { type: 'image/png' })]),
			cancelable: true
		});
		zone.dispatchEvent(file);
		expect(file.defaultPrevented).toBe(true);
		await vi.waitFor(() => expect(ondrop).toHaveBeenCalledOnce());
		expect(ondrop.mock.calls[0][0].entries[0].kind).toBe('image');
	});

	it('imports pasted text when enabled for a collection', async () => {
		const { ondrop, zone } = setup({ enablePaste: true, pasteFilesOnly: false });
		zone.dispatchEvent(new ClipboardEvent('paste', { clipboardData: transfer([], 'Quick idea'), cancelable: true }));
		await vi.waitFor(() => expect(ondrop).toHaveBeenCalledOnce());
		expect(ondrop.mock.calls[0][0].entries[0].text).toBe('Quick idea');
	});

	it('blocks concurrent imports while still cancelling browser drop navigation', async () => {
		let finish!: () => void;
		const ondrop = vi.fn(() => new Promise<void>((resolve) => { finish = resolve; }));
		const { zone } = setup({ ondrop });
		const nextDrop = () => drop(transfer([], 'one'));
		zone.dispatchEvent(nextDrop());
		await vi.waitFor(() => expect(ondrop).toHaveBeenCalledOnce());
		const second = nextDrop();
		zone.dispatchEvent(second);
		expect(second.defaultPrevented).toBe(true);
		expect(ondrop).toHaveBeenCalledOnce();
		finish();
	});

	it('shows read failures and allows retry', async () => {
		const { ondrop, zone } = setup();
		const file = new File(['bad'], 'bad.txt');
		vi.spyOn(file, 'text').mockRejectedValue(new Error('File unavailable'));
		zone.dispatchEvent(drop(transfer([file])));
		await vi.waitFor(() => expect(document.querySelector('[role="alert"]')?.textContent).toBe('File unavailable'));
		expect(ondrop).not.toHaveBeenCalled();
		zone.dispatchEvent(drop(transfer([], 'retry')));
		await vi.waitFor(() => expect(ondrop).toHaveBeenCalledOnce());
		expect(document.querySelector('[role="alert"]')).toBeNull();
	});
});
