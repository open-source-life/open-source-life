// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_BOOTSTRAP } from '../api/fixtures';
import { appStore } from '../state/store.svelte';
import WikiView from './WikiView.svelte';

let component: ReturnType<typeof mount> | undefined;

async function flushAsync() {
	await new Promise((r) => setTimeout(r, 0));
	flushSync();
}

beforeEach(() => {
	appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
});

afterEach(async () => {
	if (component) {
		await unmount(component);
		component = undefined;
	}
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

describe('WikiView (minimal Obsidian-compatible notes)', () => {
	it('renders vault notes cleanly and supports direct create, edit, and delete for owners', async () => {
		const initialItems = [
			{ path: 'Notes', name: 'Notes', is_dir: true, size: 0 },
			{ path: 'Notes/Daily.md', name: 'Daily.md', is_dir: false, size: 140, mime: 'text/markdown' },
			{ path: 'Notes/Second.md', name: 'Second.md', is_dir: false, size: 80, mime: 'text/markdown' },
			{ path: 'Docs/Spec.pdf', name: 'Spec.pdf', is_dir: false, size: 2048, mime: 'application/pdf' }
		];
		let currentItems = [...initialItems];
		vi.spyOn(appStore.api, 'getWikiTree').mockImplementation(async () => ({
			directory: '/Users/test/ObsidianVault',
			items: currentItems
		}));
		vi.spyOn(appStore.api, 'getWikiFileText').mockImplementation(async (path) => {
			if (path === 'Notes/Daily.md') {
				return [
					'---',
					'tags: [focus, daily]',
					'status: active',
					'---',
					'# Daily',
					'See [[Second]] and ==key insight==.',
					'',
					'> [!tip] Keep it simple',
					'> Edit anywhere.'
				].join('\n');
			}
			return '# Second\nLinked note body.';
		});
		const deleteSpy = vi.spyOn(appStore.api, 'deleteWikiPath').mockImplementation(async (path) => {
			currentItems = currentItems.filter((item) => item.path !== path);
			return { status: 'deleted', path };
		});
		const putSpy = vi.spyOn(appStore.api, 'putWikiFile').mockImplementation(async (path) => {
			const entry = { path, name: path.split('/').at(-1) || path, is_dir: false, size: 10, mime: 'text/markdown' };
			currentItems = [...currentItems, entry];
			return { file: entry };
		});

		component = mount(WikiView, { target: document.body, props: { active: true } });
		flushSync();
		await flushAsync();
		await flushAsync();

		// No snapshot bar or folder-path clutter on the Wiki screen.
		expect(document.body.textContent).not.toContain('Live folder');
		expect(document.body.textContent).not.toContain('/Users/test/ObsidianVault');
		expect(document.querySelector('[aria-label="Vault snapshots"]')).toBeNull();
		expect(document.querySelector('[aria-label="New note"]')).toBeTruthy();
		expect(document.querySelector('[aria-label="Edit"]')).toBeTruthy();
		expect(document.querySelector('[aria-label="Delete"]')).toBeTruthy();

		// Explorer header always provides a vault-level Open vault in Obsidian button (desktop & mobile).
		const vaultObsidianLink = document.querySelector<HTMLAnchorElement>('.kb-explorer-head a[aria-label="Open vault in Obsidian"]')!;
		expect(vaultObsidianLink).toBeTruthy();
		expect(vaultObsidianLink.classList.contains('kb-mobile-only')).toBe(false);
		expect(vaultObsidianLink.getAttribute('href')).toBe('obsidian://open?vault=ObsidianVault');

		// Open in Obsidian button in reader header targets the selected file via official Obsidian URI.
		const obsidianLink = document.querySelector<HTMLAnchorElement>('.kb-head-actions a[aria-label="Open in Obsidian"]')!;
		expect(obsidianLink).toBeTruthy();
		expect(obsidianLink.getAttribute('href')).toBe(
			'obsidian://open?path=%2FUsers%2Ftest%2FObsidianVault%2FNotes%2FDaily.md'
		);

		// Obsidian display names strip `.md` while non-md files show extension badge.
		const fileRows = Array.from(document.querySelectorAll<HTMLButtonElement>('.tree-file'));
		expect(fileRows.map((r) => r.querySelector('.tree-name')?.textContent?.trim())).toEqual([
			'Spec.pdf',
			'Daily',
			'Second'
		]);
		expect(fileRows[0].querySelector('.tree-ext')?.textContent?.trim()).toBe('PDF');
		expect(fileRows[1].querySelector('.tree-ext')).toBeNull();

		// Note title deduplicates leading H1, renders frontmatter tags & properties, callouts & highlights.
		expect(document.querySelector('.kb-note-title')?.textContent?.trim()).toBe('Daily');
		expect(document.querySelectorAll('.kb-markdown h1')).toHaveLength(0);
		expect(document.querySelector('.kb-frontmatter')?.textContent).toContain('#focus');
		expect(document.querySelector('.kb-props-toggle')?.textContent).toContain('Properties');
		expect(document.querySelector('.obs-callout-success')?.textContent).toContain('Keep it simple');
		expect(document.querySelector('.obs-mark')?.textContent).toBe('key insight');

		// Clicking a wikilink navigates directly to the target note.
		const wikiLink = document.querySelector<HTMLAnchorElement>('[data-wikilink="Notes/Second.md"]')!;
		expect(wikiLink).toBeTruthy();
		wikiLink.click();
		flushSync();
		await flushAsync();
		await flushAsync();

		expect(document.querySelector('.kb-note-title')?.textContent?.trim()).toBe('Second');
		expect(document.querySelector('.kb-markdown')?.textContent).toContain('Linked note body.');
		expect(
			document.querySelector<HTMLAnchorElement>('.kb-head-actions a[aria-label="Open in Obsidian"]')?.getAttribute('href')
		).toBe('obsidian://open?path=%2FUsers%2Ftest%2FObsidianVault%2FNotes%2FSecond.md');

		// Two-tap direct delete removes the currently open note cleanly.
		document.querySelector<HTMLButtonElement>('[aria-label="Delete"]')!.click();
		flushSync();
		const confirmBtn = document.querySelector<HTMLButtonElement>('.kb-delete-confirm .btn-danger')!;
		expect(confirmBtn).toBeTruthy();
		confirmBtn.click();
		await vi.waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('Notes/Second.md'));

		// Creating a new note via the + button writes a markdown file directly.
		document.querySelector<HTMLButtonElement>('[aria-label="New note"]')!.click();
		flushSync();
		const titleInput = document.querySelector<HTMLInputElement>('[aria-label="Note title"]')!;
		const bodyInput = document.querySelector<HTMLTextAreaElement>('[aria-label="Note content"]')!;
		titleInput.value = 'Quick idea';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		bodyInput.value = 'Simple and minimal.';
		bodyInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		const saveBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.kb-head-actions button')).find(
			(b) => b.textContent?.trim() === 'Save'
		)!;
		saveBtn.click();
		await vi.waitFor(() =>
			expect(putSpy).toHaveBeenCalledWith('Quick idea.md', 'Simple and minimal.', 'text/markdown; charset=utf-8', {
				unique: true
			})
		);
	});

	it('allocates a unique filename instead of overwriting an existing Untitled or same-titled note', async () => {
		let currentItems = [
			{ path: 'Untitled.md', name: 'Untitled.md', is_dir: false, size: 20, mime: 'text/markdown' }
		];
		const savedBodies = new Map<string, string>([['Untitled.md', 'First note']]);
		vi.spyOn(appStore.api, 'getWikiTree').mockImplementation(async () => ({
			items: currentItems
		}));
		vi.spyOn(appStore.api, 'getWikiFileText').mockImplementation(async (path) => savedBodies.get(path) ?? '');
		const putSpy = vi.spyOn(appStore.api, 'putWikiFile').mockImplementation(async (path, body) => {
			const entry = { path, name: path.split('/').at(-1) || path, is_dir: false, size: String(body).length, mime: 'text/markdown' };
			savedBodies.set(path, String(body));
			currentItems = [...currentItems.filter((item) => item.path !== path), entry];
			return { file: entry };
		});

		component = mount(WikiView, { target: document.body, props: { active: true } });
		flushSync();
		await flushAsync();
		await flushAsync();

		// Creating a new note with an empty title picks Untitled 2.md and never overwrites Untitled.md.
		document.querySelector<HTMLButtonElement>('[aria-label="New note"]')!.click();
		flushSync();
		let titleInput = document.querySelector<HTMLInputElement>('[aria-label="Note title"]')!;
		let bodyInput = document.querySelector<HTMLTextAreaElement>('[aria-label="Note content"]')!;
		expect(titleInput.placeholder).toBe('Untitled 2');
		bodyInput.value = 'Second note';
		bodyInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		Array.from(document.querySelectorAll<HTMLButtonElement>('.kb-head-actions button'))
			.find((b) => b.textContent?.trim() === 'Save')!
			.click();
		await vi.waitFor(() =>
			expect(putSpy).toHaveBeenCalledWith('Untitled 2.md', 'Second note', 'text/markdown; charset=utf-8', {
				unique: true
			})
		);
		await flushAsync();

		// Explicitly typing "Untitled" when Untitled.md and Untitled 2.md exist creates Untitled 3.md instead.
		document.querySelector<HTMLButtonElement>('[aria-label="New note"]')!.click();
		flushSync();
		titleInput = document.querySelector<HTMLInputElement>('[aria-label="Note title"]')!;
		bodyInput = document.querySelector<HTMLTextAreaElement>('[aria-label="Note content"]')!;
		expect(titleInput.placeholder).toBe('Untitled 3');
		titleInput.value = 'Untitled';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		bodyInput.value = 'Third note';
		bodyInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		Array.from(document.querySelectorAll<HTMLButtonElement>('.kb-head-actions button'))
			.find((b) => b.textContent?.trim() === 'Save')!
			.click();
		await vi.waitFor(() =>
			expect(putSpy).toHaveBeenCalledWith('Untitled 3.md', 'Third note', 'text/markdown; charset=utf-8', {
				unique: true
			})
		);
		expect(savedBodies.get('Untitled.md')).toBe('First note');
		expect(savedBodies.get('Untitled 2.md')).toBe('Second note');
		expect(savedBodies.get('Untitled 3.md')).toBe('Third note');
	});

	it('links empty vault state to New note, Open vault in Obsidian, and Vault settings for owners', async () => {
		vi.spyOn(appStore.api, 'getWikiTree').mockResolvedValue({
			directory: '/Users/test/My Vault',
			items: []
		});
		const openSidebar = vi.spyOn(appStore, 'openSidebar').mockImplementation(() => {});

		component = mount(WikiView, { target: document.body, props: { active: true } });
		flushSync();
		await flushAsync();

		const settingsBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.kb-empty button')).find((b) =>
			b.textContent?.includes('Vault settings')
		)!;
		expect(settingsBtn).toBeTruthy();
		settingsBtn.click();
		expect(openSidebar).toHaveBeenCalledWith({ kind: 'sync' });

		const explorerVaultObsidian = document.querySelector<HTMLAnchorElement>(
			'.kb-explorer-head a[aria-label="Open vault in Obsidian"]'
		)!;
		expect(explorerVaultObsidian).toBeTruthy();
		expect(explorerVaultObsidian.getAttribute('href')).toBe('obsidian://open?vault=My%20Vault');

		const emptyObsidian = document.querySelector<HTMLAnchorElement>('.kb-empty a[aria-label="Open vault in Obsidian"]')!;
		expect(emptyObsidian).toBeTruthy();
		expect(emptyObsidian.getAttribute('href')).toBe('obsidian://open?vault=My%20Vault');
	});

	it('routes Open in Obsidian through openExternal on desktop app and hides it for non-owners', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true, mode: 'local' };
		vi.spyOn(appStore.api, 'getWikiTree').mockResolvedValue({
			directory: '/Users/test/My Vault',
			items: [{ path: 'Notes/Daily.md', name: 'Daily.md', is_dir: false, size: 100, mime: 'text/markdown' }]
		});
		vi.spyOn(appStore.api, 'getWikiFileText').mockResolvedValue('# Daily\nHello');
		vi.spyOn(appStore.api, 'isDesktopApp').mockReturnValue(true);
		const externalSpy = vi.spyOn(appStore.api, 'openExternal').mockResolvedValue(true);

		component = mount(WikiView, { target: document.body, props: { active: true } });
		flushSync();
		await flushAsync();
		await flushAsync();

		const link = document.querySelector<HTMLAnchorElement>('.kb-head-actions a[aria-label="Open in Obsidian"]')!;
		expect(link.getAttribute('href')).toBe('obsidian://open?path=%2FUsers%2Ftest%2FMy%20Vault%2FNotes%2FDaily.md');
		link.click();
		expect(externalSpy).toHaveBeenCalledWith('obsidian://open?path=%2FUsers%2Ftest%2FMy%20Vault%2FNotes%2FDaily.md');

		// Non-owners do not see the local Obsidian app link.
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: false };
		flushSync();
		expect(document.querySelector('a[aria-label="Open in Obsidian"]')).toBeNull();
		expect(document.querySelector('a[aria-label="Open vault in Obsidian"]')).toBeNull();
	});

	it('shows a confirmation modal/sheet before exiting note editing via Cancel, file switch, or workspace switch', async () => {
		const initialItems = [
			{ path: 'Notes/Daily.md', name: 'Daily.md', is_dir: false, size: 100, mime: 'text/markdown' },
			{ path: 'Notes/Second.md', name: 'Second.md', is_dir: false, size: 80, mime: 'text/markdown' }
		];
		vi.spyOn(appStore.api, 'getWikiTree').mockResolvedValue({ items: initialItems });
		vi.spyOn(appStore.api, 'getWikiFileText').mockImplementation(async (path) =>
			path === 'Notes/Daily.md' ? 'Original daily body' : 'Second body'
		);
		const putSpy = vi.spyOn(appStore.api, 'putWikiFile').mockResolvedValue({
			file: initialItems[0]
		});

		component = mount(WikiView, { target: document.body, props: { active: true } });
		flushSync();
		await flushAsync();
		await flushAsync();

		// Enter edit mode on Daily.md
		document.querySelector<HTMLButtonElement>('[aria-label="Edit"]')!.click();
		flushSync();
		await flushAsync();

		const bodyInput = document.querySelector<HTMLTextAreaElement>('[aria-label="Note content"]')!;
		expect(bodyInput.value).toBe('Original daily body');
		bodyInput.value = 'Edited unsaved body';
		bodyInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		// Clicking Cancel opens the confirmation sheet instead of exiting immediately
		const cancelBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.kb-head-actions button')).find(
			(b) => b.textContent?.trim() === 'Cancel'
		)!;
		cancelBtn.click();
		flushSync();

		const dialog = document.querySelector<HTMLDialogElement>('dialog.confirm-sheet')!;
		expect(dialog.hasAttribute('open')).toBe(true);
		expect(dialog.textContent).toContain('Exit note editor?');
		expect(dialog.textContent).not.toContain('Save & exit');
		expect(dialog.textContent).toContain('Discard & exit');

		// Clicking Keep editing closes the sheet and preserves the draft
		const keepBtn = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Keep editing'
		)!;
		keepBtn.click();
		flushSync();
		expect(dialog.hasAttribute('open')).toBe(false);
		expect(document.querySelector<HTMLTextAreaElement>('[aria-label="Note content"]')?.value).toBe('Edited unsaved body');

		// Switching to another file while editing opens the sheet; Discard & exit leaves without saving and switches files
		const secondRow = Array.from(document.querySelectorAll<HTMLButtonElement>('.tree-file')).find((b) =>
			b.textContent?.includes('Second')
		)!;
		secondRow.click();
		flushSync();
		expect(dialog.hasAttribute('open')).toBe(true);

		const discardExitBtn = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Discard & exit'
		)!;
		discardExitBtn.click();
		flushSync();
		await flushAsync();
		await flushAsync();
		expect(putSpy).not.toHaveBeenCalled();
		expect(dialog.hasAttribute('open')).toBe(false);
		expect(document.querySelector('.kb-note-title')?.textContent?.trim()).toBe('Second');

		// External workspace switch guard also triggers the approval sheet
		document.querySelector<HTMLButtonElement>('[aria-label="Edit"]')!.click();
		flushSync();
		await flushAsync();
		const navigated = vi.fn();
		const intercepted = appStore.guardExit('wiki', navigated);
		flushSync();
		expect(intercepted).toBe(true);
		expect(navigated).not.toHaveBeenCalled();
		expect(dialog.hasAttribute('open')).toBe(true);

		const exitBtn = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Exit editing'
		)!;
		exitBtn.click();
		flushSync();
		expect(navigated).toHaveBeenCalledTimes(1);
		expect(dialog.hasAttribute('open')).toBe(false);
	});
});
