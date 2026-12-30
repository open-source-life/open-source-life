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
	vi.spyOn(appStore.api, 'getWikiSnapshots').mockResolvedValue({ snapshots: [] });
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

		// No snapshot bar, folder-path clutter, or collapsible history icon button on the Wiki screen.
		expect(document.body.textContent).not.toContain('Live folder');
		expect(document.body.textContent).not.toContain('/Users/test/ObsidianVault');
		expect(document.querySelector('[aria-label="Vault snapshots"]')).toBeNull();
		expect(document.querySelector('[aria-label="File history"]')).toBeNull();
		expect(document.querySelector('[aria-label="File versions"]')).toBeTruthy();
		expect(document.querySelector('[aria-label="New note"]')).toBeTruthy();
		expect(document.querySelector('[aria-label="Edit"]')).toBeTruthy();
		expect(document.querySelector('[aria-label="Delete"]')).toBeTruthy();

		// Explorer header always provides a vault-level Open vault in Obsidian button (desktop & mobile).
		const vaultObsidianLink = document.querySelector<HTMLAnchorElement>('.wiki-explorer-head a[aria-label="Open vault in Obsidian"]')!;
		expect(vaultObsidianLink).toBeTruthy();
		expect(vaultObsidianLink.classList.contains('wiki-mobile-only')).toBe(false);
		expect(vaultObsidianLink.getAttribute('href')).toBe('obsidian://open?vault=ObsidianVault');

		// Open in Obsidian button in reader header targets the selected file via official Obsidian URI.
		const obsidianLink = document.querySelector<HTMLAnchorElement>('.wiki-head-actions a[aria-label="Open in Obsidian"]')!;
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
		expect(document.querySelector('.wiki-note-title')?.textContent?.trim()).toBe('Daily');
		expect(document.querySelectorAll('.wiki-markdown h1')).toHaveLength(0);
		expect(document.querySelector('.wiki-frontmatter')?.textContent).toContain('#focus');
		expect(document.querySelector('.wiki-props-toggle')?.textContent).toContain('Properties');
		expect(document.querySelector('.obs-callout-success')?.textContent).toContain('Keep it simple');
		expect(document.querySelector('.obs-mark')?.textContent).toBe('key insight');

		// Clicking a wikilink navigates directly to the target note.
		const wikiLink = document.querySelector<HTMLAnchorElement>('[data-wikilink="Notes/Second.md"]')!;
		expect(wikiLink).toBeTruthy();
		wikiLink.click();
		flushSync();
		await flushAsync();
		await flushAsync();

		expect(document.querySelector('.wiki-note-title')?.textContent?.trim()).toBe('Second');
		expect(document.querySelector('.wiki-markdown')?.textContent).toContain('Linked note body.');
		expect(
			document.querySelector<HTMLAnchorElement>('.wiki-head-actions a[aria-label="Open in Obsidian"]')?.getAttribute('href')
		).toBe('obsidian://open?path=%2FUsers%2Ftest%2FObsidianVault%2FNotes%2FSecond.md');

		// Two-tap direct delete removes the currently open note cleanly.
		document.querySelector<HTMLButtonElement>('[aria-label="Delete"]')!.click();
		flushSync();
		const confirmBtn = document.querySelector<HTMLButtonElement>('.wiki-delete-confirm .btn-danger')!;
		expect(confirmBtn).toBeTruthy();
		confirmBtn.click();
		await vi.waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('Notes/Second.md'));

		// Creating a new note via the + button writes into Inbox/ by default.
		document.querySelector<HTMLButtonElement>('[aria-label="New note"]')!.click();
		flushSync();
		expect(document.querySelector('.wiki-reader-head .wiki-crumb-dir')?.textContent?.trim()).toBe('Inbox');
		const titleInput = document.querySelector<HTMLInputElement>('[aria-label="Note title"]')!;
		const bodyInput = document.querySelector<HTMLTextAreaElement>('[aria-label="Note content"]')!;
		titleInput.value = 'Quick idea';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		bodyInput.value = 'Simple and minimal.';
		bodyInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		const saveBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.wiki-head-actions button')).find(
			(b) => b.textContent?.trim() === 'Save'
		)!;
		saveBtn.click();
		await vi.waitFor(() =>
			expect(putSpy).toHaveBeenCalledWith('Inbox/Quick idea.md', 'Simple and minimal.', 'text/markdown; charset=utf-8', {
				unique: true
			})
		);
	});

	it('defaults new notes to Inbox/YYYY-MM-DD-HH-mm-ss.md, respects explicit folders, and never overwrites existing notes', async () => {
		vi.useFakeTimers();
		vi.setSystemTime(new Date(2026, 11, 28, 23, 35, 27));
		const stamp = '2026-12-28-23-35-27';
		let currentItems = [
			{ path: `Inbox/${stamp}.md`, name: `${stamp}.md`, is_dir: false, size: 20, mime: 'text/markdown' }
		];
		const savedBodies = new Map<string, string>([[`Inbox/${stamp}.md`, 'First note']]);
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

		try {
			component = mount(WikiView, { target: document.body, props: { active: true } });
			flushSync();
			await vi.advanceTimersByTimeAsync(0);
			flushSync();
			await vi.advanceTimersByTimeAsync(0);
			flushSync();

			// Creating a new note with an empty title picks Inbox/2026-12-28-23-35-27 2.md and never overwrites existing.
			document.querySelector<HTMLButtonElement>('[aria-label="New note"]')!.click();
			flushSync();
			let titleInput = document.querySelector<HTMLInputElement>('[aria-label="Note title"]')!;
			let bodyInput = document.querySelector<HTMLTextAreaElement>('[aria-label="Note content"]')!;
			expect(titleInput.placeholder).toBe(`${stamp} 2`);
			bodyInput.value = 'Second note';
			bodyInput.dispatchEvent(new Event('input', { bubbles: true }));
			flushSync();
			Array.from(document.querySelectorAll<HTMLButtonElement>('.wiki-head-actions button'))
				.find((b) => b.textContent?.trim() === 'Save')!
				.click();
			await vi.advanceTimersByTimeAsync(0);
			flushSync();
			expect(putSpy).toHaveBeenCalledWith(`Inbox/${stamp} 2.md`, 'Second note', 'text/markdown; charset=utf-8', {
				unique: true
			});

			// Explicitly typing the colliding timestamp creates Inbox/... 3.md instead of overwriting.
			document.querySelector<HTMLButtonElement>('[aria-label="New note"]')!.click();
			flushSync();
			titleInput = document.querySelector<HTMLInputElement>('[aria-label="Note title"]')!;
			bodyInput = document.querySelector<HTMLTextAreaElement>('[aria-label="Note content"]')!;
			expect(titleInput.placeholder).toBe(`${stamp} 3`);
			titleInput.value = stamp;
			titleInput.dispatchEvent(new Event('input', { bubbles: true }));
			bodyInput.value = 'Third note';
			bodyInput.dispatchEvent(new Event('input', { bubbles: true }));
			flushSync();
			Array.from(document.querySelectorAll<HTMLButtonElement>('.wiki-head-actions button'))
				.find((b) => b.textContent?.trim() === 'Save')!
				.click();
			await vi.advanceTimersByTimeAsync(0);
			flushSync();
			expect(putSpy).toHaveBeenCalledWith(`Inbox/${stamp} 3.md`, 'Third note', 'text/markdown; charset=utf-8', {
				unique: true
			});

			// Typing an explicit folder path respects that folder instead of prepending Inbox/.
			document.querySelector<HTMLButtonElement>('[aria-label="New note"]')!.click();
			flushSync();
			titleInput = document.querySelector<HTMLInputElement>('[aria-label="Note title"]')!;
			bodyInput = document.querySelector<HTMLTextAreaElement>('[aria-label="Note content"]')!;
			titleInput.value = 'Documents/Project Spec';
			titleInput.dispatchEvent(new Event('input', { bubbles: true }));
			bodyInput.value = 'Spec body';
			bodyInput.dispatchEvent(new Event('input', { bubbles: true }));
			flushSync();
			expect(document.querySelector('.wiki-reader-head .wiki-crumb-dir')).toBeNull();
			Array.from(document.querySelectorAll<HTMLButtonElement>('.wiki-head-actions button'))
				.find((b) => b.textContent?.trim() === 'Save')!
				.click();
			await vi.advanceTimersByTimeAsync(0);
			flushSync();
			expect(putSpy).toHaveBeenCalledWith('Documents/Project Spec.md', 'Spec body', 'text/markdown; charset=utf-8', {
				unique: true
			});

			expect(savedBodies.get(`Inbox/${stamp}.md`)).toBe('First note');
			expect(savedBodies.get(`Inbox/${stamp} 2.md`)).toBe('Second note');
			expect(savedBodies.get(`Inbox/${stamp} 3.md`)).toBe('Third note');
			expect(savedBodies.get('Documents/Project Spec.md')).toBe('Spec body');
		} finally {
			vi.useRealTimers();
		}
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

		const settingsBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.wiki-empty button')).find((b) =>
			b.textContent?.includes('Vault settings')
		)!;
		expect(settingsBtn).toBeTruthy();
		settingsBtn.click();
		expect(openSidebar).toHaveBeenCalledWith({ kind: 'sync' });

		const explorerVaultObsidian = document.querySelector<HTMLAnchorElement>(
			'.wiki-explorer-head a[aria-label="Open vault in Obsidian"]'
		)!;
		expect(explorerVaultObsidian).toBeTruthy();
		expect(explorerVaultObsidian.getAttribute('href')).toBe('obsidian://open?vault=My%20Vault');

		const emptyObsidian = document.querySelector<HTMLAnchorElement>('.wiki-empty a[aria-label="Open vault in Obsidian"]')!;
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

		const link = document.querySelector<HTMLAnchorElement>('.wiki-head-actions a[aria-label="Open in Obsidian"]')!;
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
		const cancelBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.wiki-head-actions button')).find(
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
		expect(document.querySelector('.wiki-note-title')?.textContent?.trim()).toBe('Second');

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

	it('always shows all file versions inline without a history icon button and supports switching, keyboard nav, and restore', async () => {
		const latestAt = '2026-12-28T16:30:00Z';
		const olderAt = '2026-12-27T10:15:00Z';
		const deletedAt = '2026-12-26T08:00:00Z';

		vi.spyOn(appStore.api, 'getWikiTree').mockResolvedValue({
			items: [
				{
					path: 'Notes/Daily.md',
					name: 'Daily.md',
					is_dir: false,
					size: 120,
					mime: 'text/markdown',
					sha256: 'sha-latest'
				}
			]
		});
		const snapshotsSpy = vi.spyOn(appStore.api, 'getWikiSnapshots').mockResolvedValue({
			snapshots: [
				{ at: latestAt, summary: 'Updated Daily.md', count: 1, paths: ['Notes/Daily.md'], sha256: 'sha-latest' },
				{ at: olderAt, summary: 'Updated Daily.md', count: 1, paths: ['Notes/Daily.md'], sha256: 'sha-older' },
				{ at: deletedAt, summary: 'Deleted Daily.md', count: 1, paths: ['Notes/Daily.md'], sha256: '', deleted: true }
			]
		});
		const fileSpy = vi.spyOn(appStore.api, 'getWikiFileText').mockImplementation(async (_path, at) => {
			if (at === olderAt) return '# Daily\nOlder snapshot body.';
			if (at === deletedAt) throw new Error('File not found');
			return '# Daily\nCurrent live body.';
		});
		const restoreSpy = vi.spyOn(appStore.api, 'restoreWikiFile').mockResolvedValue({
			file: {
				path: 'Notes/Daily.md',
				name: 'Daily.md',
				is_dir: false,
				size: 120,
				mime: 'text/markdown',
				sha256: 'sha-restored'
			}
		});

		component = mount(WikiView, { target: document.body, props: { active: true } });
		flushSync();
		await flushAsync();
		await flushAsync();

		// History icon button is gone; versions toggle bar is immediately visible and expanded.
		expect(document.querySelector('[aria-label="File history"]')).toBeNull();
		expect(snapshotsSpy).toHaveBeenCalledWith('Notes/Daily.md', 100, expect.any(AbortSignal));

		const versionButtons = Array.from(document.querySelectorAll<HTMLButtonElement>('[data-version-btn]'));
		// Latest matching snapshot merges into Live rather than duplicating it: [Live, older, deleted]
		expect(versionButtons).toHaveLength(3);
		expect(versionButtons[0].getAttribute('aria-pressed')).toBe('true');
		expect(versionButtons[0].textContent).toContain('Live');
		expect(versionButtons[1].getAttribute('aria-pressed')).toBe('false');
		expect(versionButtons[2].textContent).toContain('Deleted');
		expect(document.querySelector('.wiki-restore-btn')).toBeNull();
		expect(document.querySelector('.wiki-markdown')?.textContent).toContain('Current live body.');

		// Clicking an older version switches directly without a second banner and shows Restore.
		versionButtons[1].click();
		flushSync();
		await flushAsync();
		await flushAsync();

		expect(fileSpy).toHaveBeenCalledWith('Notes/Daily.md', olderAt, expect.any(AbortSignal));
		expect(versionButtons[0].getAttribute('aria-pressed')).toBe('false');
		expect(versionButtons[1].getAttribute('aria-pressed')).toBe('true');
		expect(document.querySelector('.wiki-markdown')?.textContent).toContain('Older snapshot body.');
		const restoreBtn = document.querySelector<HTMLButtonElement>('.wiki-restore-btn')!;
		expect(restoreBtn).toBeTruthy();

		// Keyboard navigation switches to the deleted version (where Restore is hidden) and back to Live via Home.
		versionButtons[1].dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
		flushSync();
		await flushAsync();
		expect(versionButtons[2].getAttribute('aria-pressed')).toBe('true');
		expect(document.querySelector('.wiki-restore-btn')).toBeNull();

		versionButtons[2].dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true }));
		flushSync();
		await flushAsync();
		await flushAsync();
		expect(versionButtons[0].getAttribute('aria-pressed')).toBe('true');
		expect(document.querySelector('.wiki-markdown')?.textContent).toContain('Current live body.');

		// Restoring an older version calls restoreWikiFile and returns to Live.
		versionButtons[1].click();
		flushSync();
		await flushAsync();
		document.querySelector<HTMLButtonElement>('.wiki-restore-btn')!.click();
		await vi.waitFor(() => expect(restoreSpy).toHaveBeenCalledWith('Notes/Daily.md', olderAt));
		await flushAsync();
		expect(versionButtons[0].getAttribute('aria-pressed')).toBe('true');

		// Non-owners can still browse versions but do not see Restore.
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: false };
		flushSync();
		versionButtons[1].click();
		flushSync();
		await flushAsync();
		expect(versionButtons[1].getAttribute('aria-pressed')).toBe('true');
		expect(document.querySelector('.wiki-restore-btn')).toBeNull();
	});

	it('renders .xmind workbooks interactively with sheet tabs, map/outline views, and markdown embeds', async () => {
		const workbook = {
			sheets: [
				{
					id: 's1',
					title: 'Architecture',
					root_topic: {
						id: 'root',
						title: 'Mesh Engine',
						labels: ['core'],
						children: [
							{
								id: 'sync',
								title: 'Real-time Sync',
								notes: 'Signed Ed25519 op log',
								children: [{ id: 'hlc', title: 'HLC Clock' }]
							},
							{ id: 'float', title: 'Ideas', kind: 'detached' }
						]
					},
					relationships: [{ id: 'rel1', end1: 'sync', end2: 'float', title: 'informs' }]
				},
				{
					id: 's2',
					title: 'Roadmap',
					root_topic: { id: 'root2', title: 'Q2 Goals' }
				}
			]
		};
		vi.spyOn(appStore.api, 'getWikiTree').mockResolvedValue({
			items: [
				{ path: 'Maps/Arch.xmind', name: 'Arch.xmind', is_dir: false, size: 4096, mime: 'application/vnd.xmind.workbook' },
				{ path: 'Overview.md', name: 'Overview.md', is_dir: false, size: 64, mime: 'text/markdown' }
			]
		});
		vi.spyOn(appStore.api, 'getWikiFileText').mockResolvedValue('# Overview\n\n![[Maps/Arch.xmind#Roadmap]]');
		const xmindSpy = vi.spyOn(appStore.api, 'getWikiXMind').mockResolvedValue(workbook);

		component = mount(WikiView, { target: document.body, props: { active: true } });
		flushSync();
		await flushAsync();
		await flushAsync();
		await flushAsync();

		// Embedded ![[Maps/Arch.xmind#Roadmap]] renders the requested sheet inside Overview.md.
		expect(xmindSpy).toHaveBeenCalledWith('Maps/Arch.xmind', undefined);
		expect(document.body.textContent).toContain('Q2 Goals');

		// Selecting the .xmind file in the tree opens the full interactive viewer.
		const xmindRow = Array.from(document.querySelectorAll<HTMLButtonElement>('.tree-file')).find(
			(btn) => btn.querySelector('.tree-ext')?.textContent?.trim() === 'XMIND'
		)!;
		expect(xmindRow).toBeTruthy();
		expect(xmindRow.querySelector('.tree-name')?.textContent?.trim()).toBe('Arch');
		xmindRow.click();
		flushSync();
		await flushAsync();
		await flushAsync();

		expect(document.body.textContent).toContain('Mesh Engine');
		expect(document.body.textContent).toContain('Real-time Sync');
		expect(document.body.textContent).toContain('HLC Clock');
		expect(document.body.textContent).toContain('informs');

		// Collapsing a branch hides its children and shows descendant count.
		const foldBtn = document.querySelector<HTMLButtonElement>('.xmind-fold-btn')!;
		expect(foldBtn).toBeTruthy();
		foldBtn.click();
		flushSync();
		expect(foldBtn.textContent?.trim()).toBe('+1');
		expect(document.body.textContent).not.toContain('HLC Clock');

		// Switching to Outline mode renders the outline tree cleanly.
		const outlineTab = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find(
			(b) => b.textContent?.trim() === 'Outline'
		)!;
		outlineTab.click();
		flushSync();
		expect(document.querySelector('.xmind-outline-wrap')).toBeTruthy();

		// Switching sheets displays the second sheet.
		const roadmapTab = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find(
			(b) => b.textContent?.trim() === 'Roadmap'
		)!;
		roadmapTab.click();
		flushSync();
		expect(document.body.textContent).toContain('Q2 Goals');
	});

	it('renders .concepts drawings with interactive canvas, preview toggle, and markdown embeds', async () => {
		const drawing = {
			format: 'messagepack',
			background: '#F9F9F9',
			thumbnail: 'thumb.jpg',
			layer_count: 2,
			strokes: [
				{ points: [0, 0, 120, 80], width: 3, color: '#112233' },
				{ points: [20, 40, 60, 10], width: 2, color: '#cc4422', closed: true }
			]
		};
		vi.spyOn(appStore.api, 'getWikiTree').mockResolvedValue({
			items: [
				{ path: 'Sketches/Flow.concepts', name: 'Flow.concepts', is_dir: false, size: 8192, mime: 'application/vnd.tophatch.concepts' },
				{ path: 'Notes.md', name: 'Notes.md', is_dir: false, size: 48, mime: 'text/markdown' }
			]
		});
		vi.spyOn(appStore.api, 'getWikiFileText').mockResolvedValue('# Notes\n\n![[Sketches/Flow.concepts]]');
		const conceptsSpy = vi.spyOn(appStore.api, 'getWikiConcepts').mockResolvedValue(drawing);

		component = mount(WikiView, { target: document.body, props: { active: true } });
		flushSync();
		await flushAsync();
		await flushAsync();
		await flushAsync();

		// Embedded ![[Sketches/Flow.concepts]] renders inside Notes.md.
		expect(conceptsSpy).toHaveBeenCalledWith('Sketches/Flow.concepts', undefined);
		expect(document.querySelector('.concepts-canvas')).toBeTruthy();
		expect(document.body.textContent).toContain('2 strokes');

		// Selecting the .concepts file opens the full viewer with Canvas / Preview toggle.
		const conceptsRow = Array.from(document.querySelectorAll<HTMLButtonElement>('.tree-file')).find(
			(btn) => btn.querySelector('.tree-ext')?.textContent?.trim() === 'CONCEPTS'
		)!;
		expect(conceptsRow).toBeTruthy();
		expect(conceptsRow.querySelector('.tree-name')?.textContent?.trim()).toBe('Flow');
		conceptsRow.click();
		flushSync();
		await flushAsync();
		await flushAsync();

		expect(document.querySelector('.concepts-canvas')).toBeTruthy();
		const previewTab = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find(
			(b) => b.textContent?.trim() === 'Preview'
		)!;
		expect(previewTab).toBeTruthy();
		previewTab.click();
		flushSync();
		const previewImg = document.querySelector<HTMLImageElement>('.concepts-preview-img')!;
		expect(previewImg).toBeTruthy();
		expect(previewImg.getAttribute('src')).toContain('resource=thumb.jpg');
	});
});
