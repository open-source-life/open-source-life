<script lang="ts">
	import { tick, untrack } from 'svelte';
	import type { WikiEntry, WikiSnapshot } from '../api/types';
	import {
		buildWikiTree,
		classifyWikiFile,
		displayWikiName,
		fileExtensionBadge,
		formatBytes,
		resolveWikiTarget,
		type WikiTreeNode
	} from '../wiki/tree';
	import {
		buildObsidianUri,
		extractMarkdownSection,
		parseFrontmatter,
		parseObsidianCanvas,
		renderObsidianMarkdown,
		slugifyHeading,
		splitMarkdownBaseSegments
	} from '../wiki/obsidian';
	import { commandKey, consumeKey, plainKey } from '../keyboard';
	import { formatExactTimestamp } from '../registry/formatting';
	import { stripDuplicateLeadingHeading } from '../registry/markdown';
	import { appStore } from '../state/store.svelte';
	import Icon from './Icon.svelte';
	import ConfirmSheet from './ConfirmSheet.svelte';
	import Skeleton from './Skeleton.svelte';
	import WikiBaseView from './WikiBaseView.svelte';

	let { active = true }: { active?: boolean } = $props();

	let entries = $state.raw<WikiEntry[]>([]);
	let vaultDirectory = $state('');
	let loadingTree = $state(false);
	let treeError = $state('');

	let filter = $state('');
	let collapsedDirs = $state<Record<string, boolean>>({});
	let selectedPath = $state<string | null>(null);
	let explorerOpen = $state(true);
	let mobileExplorerOpen = $state(true);

	// Optional per-file version history (live by default)
	let snapshotAt = $state('');
	let fileText = $state('');
	let loadingFile = $state(false);
	let fileError = $state('');
	let fileHistoryOpen = $state(false);
	let fileHistory = $state.raw<WikiSnapshot[]>([]);
	let pendingHeading = $state('');
	let embeddedNotes = $state<Record<string, string>>({});
	let embeddedBases = $state<Record<string, string>>({});
	let metaEntries = $state.raw<WikiEntry[] | null>(null);
	let metaCacheKey = $state('');
	let readerContentEl: HTMLDivElement | undefined = $state();

	// Minimal inline create / edit / delete state
	let editorMode = $state<'create' | 'edit' | null>(null);
	let draftTitle = $state('');
	let draftBody = $state('');
	let initialDraftTitle = $state('');
	let initialDraftBody = $state('');
	let exitSheet: ConfirmSheet | undefined = $state();
	let saving = $state(false);
	let saveError = $state('');
	let confirmDelete = $state(false);
	let deleting = $state(false);
	let restoring = $state(false);
	let titleInputEl: HTMLInputElement | undefined = $state();

	let isEditorDirty = $derived(
		editorMode !== null && (draftTitle !== initialDraftTitle || draftBody !== initialDraftBody)
	);

	let isSnapshot = $derived(snapshotAt !== '');
	let canEditFiles = $derived(appStore.canEdit);
	let treeNodes = $derived(buildWikiTree(entries, filter));
	let selectedEntry = $derived(entries.find((e) => !e.is_dir && e.path === selectedPath) ?? null);
	let selectedKind = $derived(selectedEntry ? classifyWikiFile(selectedEntry) : null);
	let canEditSelected = $derived(
		Boolean(canEditFiles && selectedEntry && (selectedKind === 'markdown' || selectedKind === 'text'))
	);
	let selectedTitle = $derived(selectedEntry ? displayWikiName(selectedEntry) : '');
	let selectedFolders = $derived.by(() => {
		if (!selectedEntry) return [] as string[];
		const parts = selectedEntry.path.split('/');
		return parts.length > 1 ? parts.slice(0, -1) : [];
	});
	let selectedFileUrl = $derived(
		selectedEntry ? appStore.api.wikiFileUrl(selectedEntry.path, snapshotAt || undefined) : ''
	);
	let preferObsidianPath = $derived(
		appStore.isLocalMode &&
			!(typeof navigator !== 'undefined' && /Android|iPhone|iPad|iPod/i.test(navigator.userAgent))
	);
	let obsidianVaultUrl = $derived(buildObsidianUri({ directory: vaultDirectory }));
	let obsidianFileUrl = $derived(
		buildObsidianUri({
			directory: vaultDirectory,
			filePath: selectedEntry?.path,
			preferPath: preferObsidianPath
		})
	);

	function openInObsidian(e: MouseEvent, uri: string) {
		if (appStore.api.isDesktopApp()) {
			e.preventDefault();
			void appStore.api.openExternal(uri);
		}
	}

	let parsedFrontmatter = $derived.by(() => {
		if (selectedKind !== 'markdown' || !fileText) return null;
		return parseFrontmatter(fileText);
	});

	let extraProperties = $derived.by(() => {
		if (!parsedFrontmatter) return [];
		return parsedFrontmatter.properties.filter((p) => {
			const k = p.key.toLowerCase();
			return k !== 'tags' && k !== 'tag' && p.values.length > 0;
		});
	});

	let baseEntries = $derived(metaEntries ?? entries);

	let noteSegments = $derived.by(() => {
		if (selectedKind !== 'markdown' || !selectedEntry || !fileText) return [];
		const parsed = parseFrontmatter(fileText);
		const body = stripDuplicateLeadingHeading(parsed.body, selectedTitle);
		if (!body.trim()) return [];
		return splitMarkdownBaseSegments(body, entries, selectedEntry.path);
	});

	let hasEmbeddedBase = $derived(noteSegments.some((s) => s.kind !== 'markdown'));

	function renderMarkdownChunk(chunk: string): string {
		if (!selectedEntry || !chunk.trim()) return '';
		const html = renderObsidianMarkdown(chunk, {
			entries,
			currentPath: selectedEntry.path,
			fileUrl: (p) => appStore.api.wikiFileUrl(p, snapshotAt || undefined)
		});
		return html.replace(
			/<div class="obs-transclude" data-embed-path="([^"]*)" data-embed-subpath="([^"]*)">([\s\S]*?)<\/div>/g,
			(original, rawPath: string, rawSub: string, titleHtml: string) => {
				const key = `${rawPath}#${rawSub}`;
				const innerHtml = embeddedNotes[key];
				if (!innerHtml) return original;
				return `<div class="obs-transclude" data-embed-path="${rawPath}" data-embed-subpath="${rawSub}">${titleHtml}<div class="obs-transclude-body">${innerHtml}</div></div>`;
			}
		);
	}

	let parsedCanvas = $derived.by(() => {
		if (selectedKind !== 'canvas' || !fileText) return null;
		return parseObsidianCanvas(fileText);
	});

	let lastRefresh = -1;
	let lastEpoch = appStore.vaultEpoch;
	let lastRequestSeq = 0;
	let treeAbort: AbortController | null = null;
	let fileAbort: AbortController | null = null;
	let embedAbort: AbortController | null = null;
	let metaAbort: AbortController | null = null;

	$effect(() => {
		const req = appStore.wikiRequest;
		if (!active || !req || req.seq === lastRequestSeq) return;
		lastRequestSeq = req.seq;
		untrack(() => {
			snapshotAt = '';
			confirmDelete = false;
			if (req.createNote && canEditFiles) {
				doStartCreateNote();
			} else if (req.path) {
				editorMode = null;
				selectedPath = req.path;
				mobileExplorerOpen = false;
			} else {
				editorMode = null;
				mobileExplorerOpen = true;
			}
			void loadTree('');
		});
	});

	$effect(() => {
		const epoch = appStore.vaultEpoch;
		if (epoch !== lastEpoch) {
			untrack(() => {
				lastEpoch = epoch;
				lastRefresh = -1;
				treeAbort?.abort();
				fileAbort?.abort();
				embedAbort?.abort();
				metaAbort?.abort();
				entries = [];
				vaultDirectory = '';
				metaEntries = null;
				metaCacheKey = '';
				selectedPath = null;
				snapshotAt = '';
				fileText = '';
				fileError = '';
				treeError = '';
				fileHistoryOpen = false;
				fileHistory = [];
				embeddedNotes = {};
				embeddedBases = {};
				editorMode = null;
				draftTitle = '';
				draftBody = '';
				initialDraftTitle = '';
				initialDraftBody = '';
				confirmDelete = false;
			});
		}
		if (!active) return;
		const refresh = appStore.recordRefreshSignal;
		const at = snapshotAt;
		untrack(() => {
			if (lastRefresh !== refresh || entries.length === 0) {
				lastRefresh = refresh;
				void loadTree(at);
			}
		});
	});

	$effect(() => {
		if (!active || !selectedEntry) {
			fileText = '';
			fileError = '';
			embeddedNotes = {};
			return;
		}
		const entry = selectedEntry;
		const kind = classifyWikiFile(entry);
		const at = snapshotAt;
		untrack(() => {
			if (kind === 'markdown' || kind === 'text' || kind === 'canvas' || kind === 'base') {
				void loadFileText(entry.path, at);
			} else {
				fileText = '';
				fileError = '';
				embeddedNotes = {};
				embeddedBases = {};
			}
			if (kind === 'base') {
				void ensureMetaEntries(at);
			}
			if (fileHistoryOpen) {
				void loadFileHistory(entry.path);
			}
		});
	});

	$effect(() => {
		if (!active || !hasEmbeddedBase) return;
		const at = snapshotAt;
		const embedPaths = noteSegments
			.filter((s): s is { kind: 'base-embed'; path: string; viewName?: string } => s.kind === 'base-embed')
			.map((s) => s.path);
		untrack(() => {
			void ensureMetaEntries(at);
			if (embedPaths.length > 0) void loadEmbeddedBases(embedPaths, at);
		});
	});

	async function ensureMetaEntries(at = snapshotAt) {
		const key = `${at}|${appStore.recordRefreshSignal}`;
		if (metaEntries && metaCacheKey === key) return;
		metaAbort?.abort();
		const ctrl = new AbortController();
		metaAbort = ctrl;
		try {
			const res = await appStore.api.getWikiTree(at || undefined, ctrl.signal, true);
			if (ctrl.signal.aborted) return;
			metaEntries = res.items ?? [];
			metaCacheKey = key;
		} catch {
			// Fall back to basic tree entries if metadata fetch fails.
		}
	}

	async function loadEmbeddedBases(paths: string[], at: string) {
		const unique = Array.from(new Set(paths)).filter((p) => !(p in embeddedBases));
		if (unique.length === 0) return;
		const next = { ...embeddedBases };
		await Promise.all(
			unique.map(async (p) => {
				try {
					next[p] = await appStore.api.getWikiFileText(p, at || undefined);
				} catch {
					// Ignore unreadable embedded base.
				}
			})
		);
		embeddedBases = next;
	}

	async function loadTree(at = snapshotAt) {
		treeAbort?.abort();
		const ctrl = new AbortController();
		treeAbort = ctrl;
		loadingTree = entries.length === 0;
		treeError = '';
		try {
			const res = await appStore.api.getWikiTree(at || undefined, ctrl.signal);
			if (ctrl.signal.aborted) return;
			entries = res.items ?? [];
			if (typeof res.directory === 'string') vaultDirectory = res.directory;
			metaEntries = null;
			metaCacheKey = '';

			if (selectedPath && !entries.some((e) => !e.is_dir && e.path === selectedPath)) {
				if (!at) selectedPath = null;
			}
			if (!selectedPath && editorMode !== 'create' && entries.length > 0) {
				const rootMd = entries.find(
					(e) => !e.is_dir && !e.path.includes('/') && classifyWikiFile(e) === 'markdown'
				);
				const firstMd = rootMd ?? entries.find((e) => !e.is_dir && classifyWikiFile(e) === 'markdown');
				const firstFile = firstMd ?? entries.find((e) => !e.is_dir);
				if (firstFile) selectedPath = firstFile.path;
			}
		} catch (err) {
			if (ctrl.signal.aborted) return;
			treeError = appStore.describeError(err);
		} finally {
			if (!ctrl.signal.aborted) loadingTree = false;
		}
	}

	async function loadFileText(path: string, at = snapshotAt) {
		fileAbort?.abort();
		const ctrl = new AbortController();
		fileAbort = ctrl;
		loadingFile = true;
		fileError = '';
		embeddedNotes = {};
		embeddedBases = {};
		try {
			const text = await appStore.api.getWikiFileText(path, at || undefined, ctrl.signal);
			if (ctrl.signal.aborted) return;
			fileText = text;
			if (selectedKind === 'markdown') void loadEmbeddedNotes(path, text, at);
			if (pendingHeading) {
				const heading = pendingHeading;
				pendingHeading = '';
				await tick();
				scrollToHeading(heading);
			}
		} catch (err) {
			if (ctrl.signal.aborted) return;
			fileError = appStore.describeError(err);
		} finally {
			if (!ctrl.signal.aborted) loadingFile = false;
		}
	}

	async function loadEmbeddedNotes(parentPath: string, markdown: string, at: string) {
		embedAbort?.abort();
		const ctrl = new AbortController();
		embedAbort = ctrl;
		const targets: { path: string; subpath: string }[] = [];
		const seen = new Set<string>();
		const pattern = /!\[\[([^\]\n]+)\]\]/g;
		let match: RegExpExecArray | null;
		while ((match = pattern.exec(markdown)) !== null) {
			const inner = match[1].split('|')[0];
			const hashIdx = inner.indexOf('#');
			const rawTarget = (hashIdx >= 0 ? inner.slice(0, hashIdx) : inner).trim();
			const subpath = (hashIdx >= 0 ? inner.slice(hashIdx + 1) : '').trim();
			const hit = resolveWikiTarget(rawTarget, entries, parentPath);
			if (!hit || hit.path === parentPath || classifyWikiFile(hit) !== 'markdown') continue;
			const key = `${hit.path}#${subpath}`;
			if (seen.has(key)) continue;
			seen.add(key);
			targets.push({ path: hit.path, subpath });
			if (targets.length >= 8) break;
		}
		if (targets.length === 0) return;

		const next: Record<string, string> = {};
		await Promise.all(
			targets.map(async ({ path, subpath }) => {
				try {
					const raw = await appStore.api.getWikiFileText(path, at || undefined, ctrl.signal);
					if (ctrl.signal.aborted) return;
					const excerpt = subpath ? extractMarkdownSection(raw, subpath) : parseFrontmatter(raw).body;
					if (!excerpt.trim()) return;
					next[`${path}#${subpath}`] = renderObsidianMarkdown(excerpt, {
						entries,
						currentPath: path,
						fileUrl: (p) => appStore.api.wikiFileUrl(p, at || undefined)
					});
				} catch {
					// Keep clickable transclusion title fallback when embedded note cannot be fetched.
				}
			})
		);
		if (!ctrl.signal.aborted && Object.keys(next).length > 0) {
			embeddedNotes = next;
		}
	}

	async function loadFileHistory(path: string) {
		try {
			const res = await appStore.api.getWikiSnapshots(path, 100);
			fileHistory = res.snapshots ?? [];
		} catch {
			fileHistory = [];
		}
	}

	function openSnapshotAt(iso: string) {
		if (!iso) {
			exitSnapshot();
			return;
		}
		editorMode = null;
		confirmDelete = false;
		snapshotAt = iso;
		if (selectedPath) {
			const entry = entries.find((e) => !e.is_dir && e.path === selectedPath);
			const kind = entry ? classifyWikiFile(entry) : null;
			if (kind === 'markdown' || kind === 'text' || kind === 'canvas' || kind === 'base') {
				void loadFileText(selectedPath, iso);
			}
		}
	}

	function exitSnapshot() {
		snapshotAt = '';
		void loadTree('');
		if (selectedPath) {
			const entry = entries.find((e) => !e.is_dir && e.path === selectedPath);
			const kind = entry ? classifyWikiFile(entry) : null;
			if (kind === 'markdown' || kind === 'text' || kind === 'canvas' || kind === 'base') {
				void loadFileText(selectedPath, '');
			}
		}
	}

	function sanitizeNotePath(rawTitle: string, folder = ''): string {
		const cleaned = rawTitle
			.replace(/\\/g, '/')
			.split('/')
			.map((seg) => seg.replace(/^\.+/, '').replace(/[\x00-\x1f<>:"|?*]/g, '-').trim())
			.filter(Boolean)
			.join('/');
		const base = cleaned || 'Untitled';
		const withExt = /\.[a-z0-9]{1,8}$/i.test(base) ? base : `${base}.md`;
		return folder ? `${folder}/${withExt}` : withExt;
	}

	function uniqueNotePath(targetPath: string, existing: WikiEntry[]): string {
		const taken = new Set(existing.map((entry) => entry.path.toLowerCase()));
		if (!taken.has(targetPath.toLowerCase())) return targetPath;
		const slashIdx = targetPath.lastIndexOf('/');
		const dir = slashIdx >= 0 ? targetPath.slice(0, slashIdx) : '';
		const fileName = slashIdx >= 0 ? targetPath.slice(slashIdx + 1) : targetPath;
		const dotIdx = fileName.lastIndexOf('.');
		const stem = dotIdx > 0 ? fileName.slice(0, dotIdx) : fileName;
		const ext = dotIdx > 0 ? fileName.slice(dotIdx) : '';
		for (let n = 2; n <= 10000; n++) {
			const candidate = `${dir ? `${dir}/` : ''}${stem} ${n}${ext}`;
			if (!taken.has(candidate.toLowerCase())) return candidate;
		}
		return `${dir ? `${dir}/` : ''}${stem} ${Date.now()}${ext}`;
	}

	let defaultCreateTitle = $derived(uniqueNotePath('Untitled.md', entries).replace(/\.md$/i, ''));

	function doStartCreateNote() {
		if (!canEditFiles) return;
		snapshotAt = '';
		fileHistoryOpen = false;
		confirmDelete = false;
		saveError = '';
		draftTitle = '';
		draftBody = '';
		initialDraftTitle = '';
		initialDraftBody = '';
		editorMode = 'create';
		mobileExplorerOpen = false;
		void tick().then(() => titleInputEl?.focus({ preventScroll: true }));
	}

	function startCreateNote() {
		if (!canEditFiles) return;
		if (editorMode) {
			exitSheet?.requestExit(doStartCreateNote);
			return;
		}
		doStartCreateNote();
	}

	async function startEditSelected() {
		if (!canEditSelected || !selectedEntry) return;
		confirmDelete = false;
		saveError = '';
		const path = selectedEntry.path;
		let body = fileText;
		if (snapshotAt) {
			snapshotAt = '';
			try {
				body = await appStore.api.getWikiFileText(path);
				fileText = body;
			} catch (err) {
				appStore.notify(appStore.describeError(err), 'error');
				return;
			}
		}
		const name = displayWikiName(selectedEntry);
		draftTitle = name;
		draftBody = body;
		initialDraftTitle = name;
		initialDraftBody = body;
		editorMode = 'edit';
		void tick().then(() => titleInputEl?.focus({ preventScroll: true }));
	}

	function finishCancelEdit() {
		editorMode = null;
		saveError = '';
	}

	function cancelEdit() {
		if (editorMode) exitSheet?.requestExit(finishCancelEdit);
	}

	function requestMobileBack() {
		if (!editorMode) {
			mobileExplorerOpen = true;
			return;
		}
		exitSheet?.requestExit(() => {
			finishCancelEdit();
			mobileExplorerOpen = true;
		});
	}

	async function saveNote(): Promise<boolean> {
		if (saving || !editorMode || !canEditFiles) return false;
		saving = true;
		saveError = '';
		try {
			if (editorMode === 'create') {
				const rawTarget = sanitizeNotePath(draftTitle.trim() || defaultCreateTitle);
				const targetPath = uniqueNotePath(rawTarget, entries);
				const res = await appStore.api.putWikiFile(targetPath, draftBody, 'text/markdown; charset=utf-8', {
					unique: true
				});
				editorMode = null;
				selectedPath = res.file.path;
				fileText = draftBody;
				appStore.bumpRecordRefresh();
				await loadTree('');
				appStore.notify('Saved', 'success');
				return true;
			} else if (selectedEntry) {
				const folder = selectedFolders.join('/');
				const oldPath = selectedEntry.path;
				const oldExt = oldPath.includes('.') ? oldPath.slice(oldPath.lastIndexOf('.')) : '.md';
				const rawName = draftTitle.trim() || displayWikiName(selectedEntry);
				const hasExt = /\.[a-z0-9]{1,8}$/i.test(rawName);
				const nextPath = sanitizeNotePath(hasExt ? rawName : `${rawName}${oldExt}`, folder);
				let finalPath = oldPath;
				if (nextPath !== oldPath) {
					const renamed = await appStore.api.renameWikiPath(oldPath, nextPath);
					finalPath = renamed.path;
				}
				const mime = selectedEntry.mime || 'text/markdown; charset=utf-8';
				const res = await appStore.api.putWikiFile(finalPath, draftBody, mime);
				editorMode = null;
				selectedPath = res.file.path;
				fileText = draftBody;
				appStore.bumpRecordRefresh();
				await loadTree('');
				appStore.notify('Saved', 'success');
				return true;
			}
			return false;
		} catch (err) {
			saveError = appStore.describeError(err);
			return false;
		} finally {
			saving = false;
		}
	}

	async function handleDeleteSelected() {
		if (!selectedEntry || !canEditFiles || deleting) return;
		if (!confirmDelete) {
			confirmDelete = true;
			return;
		}
		deleting = true;
		const targetPath = selectedEntry.path;
		try {
			await appStore.api.deleteWikiPath(targetPath);
			confirmDelete = false;
			editorMode = null;
			snapshotAt = '';
			fileHistoryOpen = false;
			selectedPath = null;
			fileText = '';
			appStore.bumpRecordRefresh();
			await loadTree('');
			appStore.notify('Deleted', 'success');
		} catch (err) {
			appStore.notify(appStore.describeError(err), 'error');
		} finally {
			deleting = false;
		}
	}

	async function handleRestoreSnapshot() {
		if (!selectedEntry || !snapshotAt || !canEditFiles || restoring) return;
		restoring = true;
		try {
			await appStore.api.restoreWikiFile(selectedEntry.path, snapshotAt);
			snapshotAt = '';
			appStore.bumpRecordRefresh();
			await loadTree('');
			await loadFileText(selectedEntry.path, '');
			appStore.notify('Restored', 'success');
		} catch (err) {
			appStore.notify(appStore.describeError(err), 'error');
		} finally {
			restoring = false;
		}
	}

	function handleEditorKeydown(event: KeyboardEvent) {
		if (exitSheet?.isOpen()) return;
		if (commandKey(event, 's')) {
			consumeKey(event);
			if (!event.repeat) void saveNote();
		} else if (plainKey(event, 'Escape')) {
			consumeKey(event);
			cancelEdit();
		}
	}

	function doSelectFile(path: string, heading = '') {
		fileHistoryOpen = false;
		confirmDelete = false;
		editorMode = null;
		snapshotAt = '';
		if (path === selectedPath) {
			mobileExplorerOpen = false;
			if (heading) scrollToHeading(heading);
			return;
		}
		pendingHeading = heading;
		selectedPath = path;
		mobileExplorerOpen = false;
		if (readerContentEl) readerContentEl.scrollTop = 0;
	}

	function selectFile(path: string, heading = '') {
		if (editorMode) {
			exitSheet?.requestExit(() => doSelectFile(path, heading));
			return;
		}
		doSelectFile(path, heading);
	}

	function scrollToHeading(heading: string) {
		const slug = slugifyHeading(heading);
		if (!slug || !readerContentEl) return;
		const el = readerContentEl.querySelector<HTMLElement>(`#${CSS.escape(slug)}`);
		el?.scrollIntoView({ behavior: 'smooth', block: 'start' });
	}

	function toggleDir(dirPath: string) {
		collapsedDirs = { ...collapsedDirs, [dirPath]: !collapsedDirs[dirPath] };
	}

	function handleMarkdownClick(e: MouseEvent) {
		const el = e.target as HTMLElement | null;
		const tagEl = el?.closest<HTMLElement>('[data-obs-tag]');
		if (tagEl) {
			e.preventDefault();
			const tag = tagEl.dataset.obsTag || '';
			if (tag) {
				filter = tag;
				explorerOpen = true;
			}
			return;
		}
		const wikiEl = el?.closest<HTMLElement>('[data-wikilink]');
		if (!wikiEl) return;
		e.preventDefault();
		const wiki = wikiEl.dataset.wikilink || '';
		const subpath = wikiEl.dataset.subpath || '';
		if (!wiki && subpath) {
			scrollToHeading(subpath);
			return;
		}
		const hit = resolveWikiTarget(wiki, entries, selectedEntry?.path);
		if (hit) {
			selectFile(hit.path, subpath);
		} else {
			appStore.notify(`"${wiki}" not found`, 'warning');
		}
	}

	function openCanvasFile(filePath: string, subpath?: string) {
		const hit = resolveWikiTarget(filePath, entries, selectedEntry?.path);
		if (hit) selectFile(hit.path, subpath?.replace(/^#/, '') || '');
	}

	function iconForFile(entry?: WikiEntry): 'file-text' | 'image' | 'mic' | 'video' | 'columns' | 'table' | 'paperclip' {
		if (!entry) return 'file-text';
		const kind = classifyWikiFile(entry);
		if (kind === 'image') return 'image';
		if (kind === 'audio') return 'mic';
		if (kind === 'video') return 'video';
		if (kind === 'base') return 'table';
		if (kind === 'canvas') return 'columns';
		if (kind === 'markdown' || kind === 'text') return 'file-text';
		return 'paperclip';
	}
</script>

{#snippet renderTree(nodes: WikiTreeNode[], depth: number)}
	{#each nodes as node (node.path)}
		{#if node.isDir}
			{@const collapsed = Boolean(collapsedDirs[node.path]) && !filter.trim()}
			<button
				type="button"
				class="tree-row tree-dir"
				style:--depth={depth}
				aria-expanded={!collapsed}
				onclick={() => toggleDir(node.path)}
			>
				<span class="tree-caret" aria-hidden="true">
					<Icon name={collapsed ? 'chevron-right' : 'chevron-down'} size={13} />
				</span>
				<span class="tree-icon" aria-hidden="true">
					<Icon name={collapsed ? 'folder' : 'folder-open'} size={15} />
				</span>
				<span class="tree-name">{node.name}</span>
			</button>
			{#if !collapsed && node.children.length > 0}
				{@render renderTree(node.children, depth + 1)}
			{/if}
		{:else}
			{@const badge = fileExtensionBadge(node.entry)}
			<button
				type="button"
				class="tree-row tree-file"
				class:is-selected={node.path === selectedPath}
				style:--depth={depth}
				onclick={() => selectFile(node.path)}
			>
				<span class="tree-caret" aria-hidden="true"></span>
				<span class="tree-icon" aria-hidden="true">
					<Icon name={iconForFile(node.entry)} size={15} />
				</span>
				<span class="tree-name">{node.entry ? displayWikiName(node.entry) : node.name}</span>
				{#if badge}
					<span class="tree-ext">{badge}</span>
				{/if}
			</button>
		{/if}
	{/each}
{/snippet}

<div class="kb-shell" class:is-snapshot={isSnapshot}>
	<div class="kb-body">
		<aside
			class="kb-explorer"
			class:is-collapsed={!explorerOpen}
			class:is-mobile-hidden={!mobileExplorerOpen}
			aria-label="Vault files"
		>
			<div class="kb-explorer-head">
				<div class="kb-search">
					<Icon name="search" size={15} />
					<input
						class="kb-search-input"
						type="search"
						placeholder="Search…"
						aria-label="Search vault"
						bind:value={filter}
					/>
					{#if filter}
						<button
							type="button"
							class="kb-search-clear"
							aria-label="Clear search"
							onclick={() => (filter = '')}
						>
							<Icon name="x" size={13} />
						</button>
					{/if}
				</div>
				{#if appStore.isOwner}
					<a
						class="btn btn-sm btn-icon"
						href={obsidianVaultUrl}
						title="Open vault in Obsidian"
						aria-label="Open vault in Obsidian"
						onclick={(e) => openInObsidian(e, obsidianVaultUrl)}
					>
						<Icon name="external" size={16} />
					</a>
				{/if}
				{#if canEditFiles}
					<button
						type="button"
						class="btn btn-sm btn-icon"
						class:is-active={editorMode === 'create'}
						title="New note"
						aria-label="New note"
						onclick={startCreateNote}
					>
						<Icon name="plus" size={16} />
					</button>
				{/if}
			</div>

			<div class="kb-tree" role="tree" aria-label="Vault">
				{#if loadingTree}
					<div class="kb-tree-pad">
						<Skeleton variant="rows" count={6} label="Loading vault" />
					</div>
				{:else if treeError}
					<div class="kb-tree-empty">
						<p class="kb-muted">{treeError}</p>
						<button type="button" class="btn btn-sm btn-subtle" onclick={() => void loadTree()}>
							Retry
						</button>
					</div>
				{:else if treeNodes.length === 0}
					<div class="kb-tree-empty">
						<p class="kb-muted">{filter.trim() ? 'No matches' : 'No notes yet'}</p>
						{#if appStore.isOwner && !filter.trim()}
							<div class="kb-empty-actions kb-mobile-only">
								<a
									class="btn btn-sm btn-subtle"
									href={obsidianVaultUrl}
									title="Open vault in Obsidian"
									aria-label="Open vault in Obsidian"
									onclick={(e) => openInObsidian(e, obsidianVaultUrl)}
								>
									<Icon name="external" size={14} />
									<span>Open Obsidian</span>
								</a>
								<button
									type="button"
									class="btn btn-sm btn-subtle"
									onclick={() => appStore.openSidebar({ kind: 'sync' })}
								>
									<Icon name="settings" size={14} />
									<span>Vault settings</span>
								</button>
							</div>
						{/if}
					</div>
				{:else}
					{@render renderTree(treeNodes, 0)}
				{/if}
			</div>
		</aside>

		<section
			class="kb-reader"
			class:is-mobile-hidden={mobileExplorerOpen}
			aria-label="Note viewer"
		>
			{#if editorMode}
				<header class="kb-reader-head">
					<div class="kb-head-left">
						<button
							type="button"
							class="btn btn-sm btn-icon kb-mobile-back"
							aria-label="Files"
							onclick={requestMobileBack}
						>
							<Icon name="arrow-left" size={16} />
						</button>
						<span class="kb-crumb-name">{editorMode === 'create' ? 'New note' : selectedTitle}</span>
					</div>
					<div class="kb-head-actions">
						<button type="button" class="btn btn-sm" disabled={saving} onclick={cancelEdit}>
							Cancel
						</button>
						<button
							type="button"
							class="btn btn-sm btn-primary"
							disabled={saving}
							onclick={() => void saveNote()}
						>
							{saving ? 'Saving…' : 'Save'}
						</button>
					</div>
				</header>

				<div class="kb-content kb-editor-wrap" onkeydown={handleEditorKeydown} role="presentation">
					<div class="kb-note kb-editor">
						{#if saveError}
							<div class="notice-error" role="alert">{saveError}</div>
						{/if}
						<input
							bind:this={titleInputEl}
							class="input kb-editor-title"
							type="text"
							aria-label="Note title"
							placeholder={editorMode === 'create' ? defaultCreateTitle : 'Untitled'}
							bind:value={draftTitle}
						/>
						<textarea
							class="textarea kb-editor-body"
							aria-label="Note content"
							placeholder="Write in Markdown…"
							bind:value={draftBody}
						></textarea>
					</div>
				</div>
			{:else if selectedEntry}
				<header class="kb-reader-head">
					<div class="kb-head-left">
						<button
							type="button"
							class="btn btn-sm btn-icon kb-mobile-back"
							aria-label="Files"
							onclick={() => (mobileExplorerOpen = true)}
						>
							<Icon name="arrow-left" size={16} />
						</button>
						<button
							type="button"
							class="btn btn-sm btn-icon kb-desktop-toggle"
							aria-label={explorerOpen ? 'Hide files' : 'Show files'}
							title={explorerOpen ? 'Hide files' : 'Show files'}
							onclick={() => (explorerOpen = !explorerOpen)}
						>
							<Icon name="columns" size={16} />
						</button>
						<div class="kb-crumb" title={selectedEntry.path}>
							{#each selectedFolders as folder}
								<span class="kb-crumb-dir">{folder}</span>
								<span class="kb-crumb-sep" aria-hidden="true">/</span>
							{/each}
							<span class="kb-crumb-name">{selectedTitle}</span>
						</div>
					</div>

					<div class="kb-head-actions">
						{#if appStore.isOwner}
							<a
								class="btn btn-sm btn-subtle kb-obsidian-btn"
								href={obsidianFileUrl}
								title="Open in Obsidian"
								aria-label="Open in Obsidian"
								onclick={(e) => openInObsidian(e, obsidianFileUrl)}
							>
								<Icon name="external" size={14} />
								<span class="kb-obsidian-label">Obsidian</span>
							</a>
						{/if}
						{#if canEditSelected}
							<button
								type="button"
								class="btn btn-sm btn-subtle"
								aria-label="Edit"
								title="Edit"
								onclick={() => void startEditSelected()}
							>
								<Icon name="edit" size={14} />
								<span>Edit</span>
							</button>
						{/if}
						{#if canEditFiles}
							{#if confirmDelete}
								<div class="kb-delete-confirm" role="group" aria-label="Confirm delete">
									<button
										type="button"
										class="btn btn-sm btn-danger"
										disabled={deleting}
										onclick={() => void handleDeleteSelected()}
									>
										{deleting ? 'Deleting…' : 'Delete?'}
									</button>
									<button
										type="button"
										class="btn btn-sm"
										disabled={deleting}
										onclick={() => (confirmDelete = false)}
									>
										Cancel
									</button>
								</div>
							{:else}
								<button
									type="button"
									class="btn btn-sm btn-icon kb-delete-btn"
									title="Delete"
									aria-label="Delete"
									onclick={() => void handleDeleteSelected()}
								>
									<Icon name="trash" size={15} />
								</button>
							{/if}
						{/if}
						<button
							type="button"
							class="btn btn-sm btn-icon"
							class:is-active={fileHistoryOpen || isSnapshot}
							title="History"
							aria-label="File history"
							onclick={() => {
								fileHistoryOpen = !fileHistoryOpen;
								if (fileHistoryOpen && selectedEntry) void loadFileHistory(selectedEntry.path);
							}}
						>
							<Icon name="clock" size={16} />
						</button>
						<a
							class="btn btn-sm btn-icon"
							href={selectedFileUrl}
							download={selectedEntry.name}
							title="Download"
							aria-label="Download"
						>
							<Icon name="download" size={16} />
						</a>
					</div>
				</header>

				{#if isSnapshot}
					<div class="kb-version-banner" role="status">
						<span>Older version · {formatExactTimestamp(snapshotAt)}</span>
						<div class="kb-version-actions">
							{#if canEditFiles}
								<button
									type="button"
									class="btn btn-sm btn-subtle"
									disabled={restoring}
									onclick={() => void handleRestoreSnapshot()}
								>
									{restoring ? 'Restoring…' : 'Restore'}
								</button>
							{/if}
							<button type="button" class="btn btn-sm btn-primary" onclick={exitSnapshot}>
								Live
							</button>
						</div>
					</div>
				{/if}

				{#if fileHistoryOpen}
					<div class="kb-history-strip" role="region" aria-label="File versions">
						{#if fileHistory.length === 0}
							<span class="kb-muted">No history</span>
						{:else}
							<button
								type="button"
								class="kb-ver-chip"
								class:is-active={!isSnapshot}
								onclick={exitSnapshot}
							>
								Live
							</button>
							{#each fileHistory as rev (rev.at + rev.sha256)}
								<button
									type="button"
									class="kb-ver-chip tabular"
									class:is-active={snapshotAt === rev.at}
									onclick={() => openSnapshotAt(rev.at)}
								>
									{formatExactTimestamp(rev.at)}{rev.deleted ? ' · deleted' : ''}
								</button>
							{/each}
						{/if}
					</div>
				{/if}

				<div class="kb-content" bind:this={readerContentEl}>
					{#if loadingFile}
						<div class="kb-note">
							<Skeleton variant="card" count={1} label="Loading note" />
						</div>
					{:else if fileError}
						<div class="kb-empty">
							<p class="kb-muted">{fileError}</p>
						</div>
					{:else if selectedKind === 'markdown'}
						<div class="kb-note">
							<h1 class="kb-note-title">{selectedTitle}</h1>

							{#if (parsedFrontmatter?.tags.length ?? 0) > 0 || extraProperties.length > 0}
								<div class="kb-frontmatter">
									{#if parsedFrontmatter && parsedFrontmatter.tags.length > 0}
										<div class="kb-tag-list">
											{#each parsedFrontmatter.tags as tag}
												<button
													type="button"
													class="kb-tag-pill"
													onclick={() => {
														filter = tag;
														explorerOpen = true;
													}}
												>
													#{tag}
												</button>
											{/each}
										</div>
									{/if}
									{#if extraProperties.length > 0}
										<details class="kb-props">
											<summary class="kb-props-toggle">
												<span>Properties</span>
												<span class="kb-props-count">{extraProperties.length}</span>
											</summary>
											<dl class="kb-props-grid">
												{#each extraProperties as prop (prop.key)}
													<dt>{prop.key}</dt>
													<dd>{prop.values.join(', ')}</dd>
												{/each}
											</dl>
										</details>
									{/if}
								</div>
							{/if}

							{#each noteSegments as seg, idx (idx)}
								{#if seg.kind === 'markdown'}
									<article
										class="kb-markdown osl-markdown"
										role="presentation"
										onclick={handleMarkdownClick}
									>
										{@html renderMarkdownChunk(seg.content)}
									</article>
								{:else if seg.kind === 'base-inline'}
									<WikiBaseView
										source={seg.source}
										entries={baseEntries}
										fileUrl={(p) => appStore.api.wikiFileUrl(p, snapshotAt || undefined)}
										onopen={(p) => selectFile(p)}
										embedded
									/>
								{:else if embeddedBases[seg.path]}
									<WikiBaseView
										source={embeddedBases[seg.path]}
										entries={baseEntries}
										fileUrl={(p) => appStore.api.wikiFileUrl(p, snapshotAt || undefined)}
										onopen={(p) => selectFile(p)}
										initialView={seg.viewName}
										embedded
									/>
								{/if}
							{/each}
						</div>
					{:else if selectedKind === 'base'}
						<div class="kb-base-stage">
							<h1 class="kb-note-title">{selectedTitle}</h1>
							<WikiBaseView
								source={fileText}
								entries={baseEntries}
								fileUrl={(p) => appStore.api.wikiFileUrl(p, snapshotAt || undefined)}
								onopen={(p) => selectFile(p)}
							/>
						</div>
					{:else if selectedKind === 'canvas' && parsedCanvas}
						<div class="kb-canvas">
							{#each parsedCanvas.nodes as node (node.id)}
								{#if node.type === 'file' && node.file}
									<button
										type="button"
										class="kb-canvas-card kb-canvas-link-card"
										onclick={() => openCanvasFile(node.file!, node.subpath)}
									>
										<Icon name="file-text" size={16} />
										<span>{node.file.replace(/\.md$/i, '')}</span>
									</button>
								{:else if node.type === 'link' && node.url}
									<a
										class="kb-canvas-card kb-canvas-link-card"
										href={node.url}
										target="_blank"
										rel="noopener noreferrer"
									>
										<Icon name="external" size={16} />
										<span>{node.url}</span>
									</a>
								{:else if node.type === 'group'}
									{#if node.label}
										<div class="kb-canvas-group">{node.label}</div>
									{/if}
								{:else if node.text}
									<div class="kb-canvas-card osl-markdown" role="presentation" onclick={handleMarkdownClick}>
										{@html renderObsidianMarkdown(node.text, {
											entries,
											currentPath: selectedEntry.path,
											fileUrl: (p) => appStore.api.wikiFileUrl(p, snapshotAt || undefined)
										})}
									</div>
								{/if}
							{/each}
						</div>
					{:else if selectedKind === 'text' || selectedKind === 'canvas'}
						<pre class="kb-pre"><code>{fileText}</code></pre>
					{:else if selectedKind === 'image'}
						<div class="kb-media-stage">
							<img class="kb-media-img" src={selectedFileUrl} alt={selectedEntry.name} />
						</div>
					{:else if selectedKind === 'audio'}
						<div class="kb-media-stage">
							<div class="kb-media-card">
								<span class="kb-media-icon" aria-hidden="true">
									<Icon name="mic" size={24} />
								</span>
								<strong>{selectedEntry.name}</strong>
								<audio class="kb-audio" controls src={selectedFileUrl}></audio>
							</div>
						</div>
					{:else if selectedKind === 'video'}
						<div class="kb-media-stage">
							<!-- svelte-ignore a11y_media_has_caption -->
							<video class="kb-video" controls src={selectedFileUrl}></video>
						</div>
					{:else if selectedKind === 'pdf'}
						<iframe class="kb-pdf" src={selectedFileUrl} title={selectedEntry.name}></iframe>
					{:else}
						<div class="kb-media-stage">
							<div class="kb-media-card">
								<span class="kb-media-icon" aria-hidden="true">
									<Icon name="paperclip" size={24} />
								</span>
								<strong>{selectedEntry.name}</strong>
								<span class="kb-muted">{formatBytes(selectedEntry.size)}</span>
								<a class="btn btn-sm btn-primary" href={selectedFileUrl} download={selectedEntry.name}>
									<Icon name="download" size={14} />
									<span>Download</span>
								</a>
							</div>
						</div>
					{/if}
				</div>
			{:else}
				<div class="kb-empty">
					<span class="empty-icon" aria-hidden="true">
						<Icon name="book-open" size={28} />
					</span>
					<h2>No notes yet</h2>
					<div class="kb-empty-actions">
						{#if canEditFiles}
							<button type="button" class="btn btn-sm btn-primary" onclick={startCreateNote}>
								<Icon name="plus" size={14} />
								<span>New note</span>
							</button>
						{/if}
						{#if appStore.isOwner}
							<a
								class="btn btn-sm btn-subtle"
								href={obsidianVaultUrl}
								title="Open vault in Obsidian"
								aria-label="Open vault in Obsidian"
								onclick={(e) => openInObsidian(e, obsidianVaultUrl)}
							>
								<Icon name="external" size={14} />
								<span>Open Obsidian</span>
							</a>
							<button
								type="button"
								class="btn btn-sm btn-subtle"
								onclick={() => appStore.openSidebar({ kind: 'sync' })}
							>
								<Icon name="settings" size={14} />
								<span>Vault settings</span>
							</button>
						{/if}
					</div>
				</div>
			{/if}
		</section>
	</div>
</div>

<ConfirmSheet
	bind:this={exitSheet}
	guardId="wiki"
	active={active && editorMode !== null}
	title="Exit note editor?"
	dirty={isEditorDirty}
	onDefaultDiscard={finishCancelEdit}
/>

<style>
	.kb-shell {
		position: relative;
		display: flex;
		flex-direction: column;
		width: 100%;
		height: 100%;
		min-width: 0;
		min-height: 0;
		background: var(--bg-surface);
		container-type: inline-size;
		container-name: wiki;
	}

	.kb-delete-btn {
		color: var(--text-muted);
	}

	.kb-delete-btn:hover {
		background: var(--tone-danger-bg);
		color: var(--tone-danger-on-container);
	}

	.kb-delete-confirm,
	.kb-version-actions,
	.kb-empty-actions {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex-wrap: wrap;
		gap: 6px;
	}

	.kb-version-banner {
		flex: none;
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 8px;
		margin: 0 18px 8px;
		padding: 10px 14px;
		border-radius: var(--radius-lg);
		background: var(--tone-warning-bg);
		color: var(--tone-warning-on-container);
		font-size: 13px;
		font-weight: 500;
	}

	.kb-editor-wrap {
		display: flex;
		flex-direction: column;
	}

	.kb-editor {
		width: 100%;
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.kb-editor-title {
		height: auto;
		min-height: 48px;
		padding: 12px 16px;
		border-radius: var(--radius-lg);
		background: var(--bg-surface);
		font-size: 22px;
		font-weight: 600;
	}

	.kb-editor-body {
		flex: 1;
		min-height: 360px;
		padding: 16px;
		border-radius: var(--radius-lg);
		background: var(--bg-surface);
		font-size: 15px;
		line-height: 1.65;
		resize: vertical;
	}

	.kb-body {
		flex: 1;
		min-height: 0;
		display: flex;
		overflow: hidden;
	}

	/* Left pane: Obsidian-style file explorer on tonal surface */
	.kb-explorer {
		flex: none;
		width: clamp(220px, 28cqi, 272px);
		min-width: 0;
		display: flex;
		flex-direction: column;
		background: var(--bg-surface);
		overflow: hidden;
		transition: width var(--motion-spatial-default), opacity var(--motion-effect-default);
	}

	.kb-explorer.is-collapsed {
		width: 0;
		opacity: 0;
		pointer-events: none;
	}

	.kb-explorer-head {
		flex: none;
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 12px 10px 8px 12px;
	}

	.kb-search {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 8px;
		height: 40px;
		padding: 0 12px;
		border-radius: var(--radius-pill);
		background: var(--bg-input);
		color: var(--text-muted);
		transition: background var(--motion-effect-fast);
	}

	.kb-search:focus-within {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.kb-search-input {
		flex: 1;
		min-width: 0;
		border: 0;
		background: transparent;
		color: var(--text-primary);
		font-size: 14px;
		outline: none;
		-webkit-appearance: none;
		appearance: none;
	}

	.kb-search-input::placeholder {
		color: var(--text-faint);
	}

	.kb-search-input:focus-visible {
		outline: none;
	}

	.kb-search-clear {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 24px;
		height: 24px;
		border-radius: var(--radius-pill);
		color: var(--text-muted);
		flex: none;
	}

	.kb-search-clear:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.kb-explorer-head .btn-icon.is-active,
	.kb-head-actions .btn-icon.is-active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		border-radius: var(--radius-btn-selected-sm);
	}

	.kb-tree {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		padding: 8px 14px 96px;
		overscroll-behavior: contain;
	}

	.kb-tree-pad,
	.kb-tree-empty {
		padding: 20px 12px;
		text-align: center;
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 10px;
	}

	.tree-row {
		display: flex;
		align-items: center;
		gap: 8px;
		width: 100%;
		min-height: 42px;
		padding: 6px 14px 6px calc(14px + var(--depth, 0) * 14px);
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-secondary);
		font-size: 13.5px;
		text-align: left;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-shape);
	}

	.tree-row:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.tree-row:active {
		background: var(--state-pressed);
		border-radius: var(--radius-sm);
		transform: scale(0.985);
	}

	.tree-row.is-selected {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-weight: 500;
	}

	.tree-row:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.tree-dir {
		font-weight: 500;
		color: var(--text-primary);
	}

	.tree-caret {
		width: 14px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex: none;
		opacity: 0.65;
	}

	.tree-icon {
		display: inline-flex;
		align-items: center;
		flex: none;
		opacity: 0.78;
	}

	.tree-name {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.tree-ext {
		flex: none;
		font-size: 10px;
		font-weight: 600;
		letter-spacing: 0.03em;
		padding: 2px 6px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high);
		color: var(--text-muted);
	}

	.tree-row.is-selected .tree-ext {
		background: color-mix(in srgb, currentColor 14%, transparent);
		color: inherit;
	}

	/* Right pane: Calm M3 Expressive rounded reading surface */
	.kb-reader {
		flex: 1;
		min-width: 0;
		min-height: 0;
		display: flex;
		flex-direction: column;
		margin: 14px 14px 14px 0;
		border-radius: var(--radius-xl);
		background: var(--bg-card);
		overflow: hidden;
		transition: margin var(--motion-spatial-default);
	}

	.kb-explorer.is-collapsed + .kb-reader {
		margin-left: 14px;
	}

	.kb-reader-head {
		flex: none;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		min-height: 58px;
		padding: 10px 18px;
	}

	.kb-head-left,
	.kb-head-actions {
		display: flex;
		align-items: center;
		gap: 4px;
		min-width: 0;
	}

	.kb-head-left {
		flex: 1;
	}

	.kb-crumb {
		display: flex;
		align-items: center;
		gap: 5px;
		min-width: 0;
		font-size: 13px;
		color: var(--text-muted);
		overflow: hidden;
	}

	.kb-crumb-dir,
	.kb-crumb-sep {
		flex: none;
		color: var(--text-faint);
	}

	.kb-crumb-name {
		color: var(--text-secondary);
		font-weight: 500;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.kb-history-strip {
		flex: none;
		display: flex;
		align-items: center;
		gap: 6px;
		overflow-x: auto;
		padding: 4px 16px 12px;
		-webkit-overflow-scrolling: touch;
	}

	.kb-ver-chip {
		flex: none;
		height: 32px;
		padding: 0 12px;
		border-radius: var(--radius-pill);
		background: var(--surface-container);
		color: var(--text-secondary);
		font-size: 12px;
		font-weight: 500;
		white-space: nowrap;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.kb-ver-chip:hover {
		background: var(--surface-container-high);
		color: var(--text-primary);
	}

	.kb-ver-chip.is-active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		border-radius: var(--radius-btn-selected-sm);
	}

	.kb-content {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		padding: 20px clamp(20px, 5cqi, 56px) 104px;
		overscroll-behavior: contain;
		-webkit-overflow-scrolling: touch;
	}

	.kb-note {
		max-width: 720px;
		margin: 0 auto;
	}

	.kb-base-stage {
		max-width: 1120px;
		margin: 0 auto;
	}

	.kb-note-title {
		margin: 0 0 14px;
		font-size: clamp(22px, 3.8cqi, 32px);
		font-weight: 650;
		line-height: 1.2;
		letter-spacing: -0.02em;
		color: var(--text-primary);
		user-select: text;
		-webkit-user-select: text;
	}

	/* Obsidian Frontmatter Properties */
	.kb-frontmatter {
		display: flex;
		flex-direction: column;
		gap: 10px;
		margin-bottom: 22px;
	}

	.kb-tag-list {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.kb-tag-pill {
		display: inline-flex;
		align-items: center;
		height: var(--btn-h-xs);
		padding: 0 12px;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 12.5px;
		font-weight: 500;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.kb-tag-pill:active {
		border-radius: var(--radius-btn-pressed-xs);
	}

	.kb-tag-pill:hover {
		background: var(--tonal-bg-hover);
	}

	.kb-props {
		border-radius: var(--radius-md);
		background: var(--surface-container-low);
		padding: 8px 12px;
	}

	.kb-props-toggle {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-size: 12.5px;
		font-weight: 500;
		color: var(--text-secondary);
		cursor: pointer;
		list-style: none;
	}

	.kb-props-toggle::-webkit-details-marker {
		display: none;
	}

	.kb-props-count {
		font-size: 11px;
		padding: 1px 7px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high);
		color: var(--text-muted);
	}

	.kb-props-grid {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		gap: 6px 14px;
		margin: 10px 0 2px;
		font-size: 13px;
	}

	.kb-props-grid dt {
		color: var(--text-muted);
		font-weight: 500;
	}

	.kb-props-grid dd {
		margin: 0;
		color: var(--text-primary);
		overflow-wrap: anywhere;
		user-select: text;
		-webkit-user-select: text;
	}

	/* Obsidian Markdown reading typography & syntax — pure tonal M3 Expressive */
	.kb-markdown {
		font-size: 15px;
		line-height: 1.72;
	}

	.kb-markdown :global(blockquote) {
		border: 0;
		padding: 12px 16px;
		border-radius: var(--radius-md);
		background: var(--surface-container-low);
		color: var(--text-secondary);
	}

	.kb-markdown :global(blockquote > :last-child) {
		margin-bottom: 0;
	}

	.kb-markdown :global(table) {
		border-collapse: separate;
		border-spacing: 0 2px;
		padding: 4px;
		border-radius: var(--radius-lg);
		background: var(--surface-container-low);
	}

	.kb-markdown :global(th),
	.kb-markdown :global(td) {
		border: 0;
		padding: 8px 12px;
	}

	.kb-markdown :global(th) {
		background: transparent;
		color: var(--text-muted);
		font-size: 12px;
	}

	.kb-markdown :global(tbody tr) {
		background: var(--bg-card);
	}

	.kb-markdown :global(tbody tr td:first-child) {
		border-top-left-radius: var(--radius-sm);
		border-bottom-left-radius: var(--radius-sm);
	}

	.kb-markdown :global(tbody tr td:last-child) {
		border-top-right-radius: var(--radius-sm);
		border-bottom-right-radius: var(--radius-sm);
	}

	.kb-markdown :global(hr) {
		height: 3px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high);
	}

	.kb-markdown :global(.kb-embed-img) {
		max-width: 100%;
		height: auto;
		border-radius: var(--radius-md);
		margin: 12px 0;
	}

	.kb-markdown :global(.kb-embed-audio) {
		width: 100%;
		max-width: 480px;
		margin: 10px 0;
	}

	.kb-markdown :global(.kb-embed-video) {
		max-width: 100%;
		max-height: 480px;
		border-radius: var(--radius-md);
		margin: 12px 0;
	}

	.kb-markdown :global(.kb-embed-missing) {
		display: inline-flex;
		padding: 2px 8px;
		border-radius: var(--radius-sm);
		background: var(--surface-container);
		color: var(--text-faint);
		font-size: 13px;
	}

	.kb-markdown :global(.osl-wikilink.is-unresolved) {
		background: transparent;
		color: var(--text-muted);
		text-decoration: underline dashed;
		text-underline-offset: 3px;
		padding-inline: 2px;
	}

	.kb-markdown :global(.obs-mark) {
		background: var(--tone-warning-bg);
		color: var(--tone-warning-on-container);
		padding: 1px 4px;
		border-radius: var(--radius-xs);
	}

	.kb-markdown :global(.obs-tag) {
		display: inline-block;
		padding: 1px 8px;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 0.88em;
		font-weight: 500;
		text-decoration: none;
	}

	.kb-markdown :global(.obs-tag:hover) {
		background: var(--tonal-bg-hover);
		text-decoration: none;
	}

	.kb-markdown :global(.obs-task-check) {
		vertical-align: -3px;
		margin-right: 6px;
		pointer-events: none;
		opacity: 0.9;
	}

	/* Obsidian Callouts — M3 Expressive tonal cards */
	.kb-markdown :global(.obs-callout) {
		margin: 14px 0;
		padding: 12px 16px;
		border-radius: var(--radius-md);
		background: var(--tone-info-bg);
		color: var(--tone-info-on-container);
	}

	.kb-markdown :global(.obs-callout-accent) {
		background: var(--tone-accent-bg);
		color: var(--tone-accent-on-container);
	}

	.kb-markdown :global(.obs-callout-success) {
		background: var(--tone-success-bg);
		color: var(--tone-success-on-container);
	}

	.kb-markdown :global(.obs-callout-warning) {
		background: var(--tone-warning-bg);
		color: var(--tone-warning-on-container);
	}

	.kb-markdown :global(.obs-callout-danger) {
		background: var(--tone-danger-bg);
		color: var(--tone-danger-on-container);
	}

	.kb-markdown :global(.obs-callout-title) {
		font-size: 13.5px;
		font-weight: 600;
		line-height: 1.4;
		cursor: default;
	}

	.kb-markdown :global(details.obs-callout > summary.obs-callout-title) {
		cursor: pointer;
	}

	.kb-markdown :global(.obs-callout-body) {
		margin-top: 6px;
		font-size: 14px;
	}

	.kb-markdown :global(.obs-callout-body > :last-child) {
		margin-bottom: 0;
	}

	/* Obsidian Note Transclusions (![[Note]]) */
	.kb-markdown :global(.obs-transclude) {
		margin: 14px 0;
		padding: 14px 16px;
		border-radius: var(--radius-md);
		background: var(--surface-container-low);
	}

	.kb-markdown :global(.obs-transclude-title) {
		display: inline-block;
		font-size: 13px;
		font-weight: 600;
		color: var(--accent);
		margin-bottom: 6px;
	}

	.kb-markdown :global(.obs-transclude-body > :last-child) {
		margin-bottom: 0;
	}

	/* Obsidian Canvas (.canvas) viewer */
	.kb-canvas {
		max-width: 960px;
		margin: 0 auto;
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
		gap: 12px;
	}

	.kb-canvas-group {
		grid-column: 1 / -1;
		font-size: 12px;
		font-weight: 600;
		color: var(--text-muted);
		padding-top: 8px;
	}

	.kb-canvas-card {
		padding: 16px;
		border-radius: var(--radius-lg);
		background: var(--surface-container-low);
		color: var(--text-primary);
		text-align: left;
		overflow: hidden;
	}

	.kb-canvas-link-card {
		display: flex;
		align-items: center;
		gap: 10px;
		font-size: 14px;
		font-weight: 500;
		color: var(--text-primary);
		text-decoration: none;
		transition: background var(--motion-effect-fast);
	}

	.kb-canvas-link-card:hover {
		background: var(--surface-container);
	}

	.kb-pre {
		max-width: 860px;
		margin: 0 auto;
		padding: 18px 20px;
		border-radius: var(--radius-lg);
		background: var(--surface-container-low);
		font-family: var(--font-mono);
		font-size: 13px;
		line-height: 1.6;
		overflow-x: auto;
		white-space: pre-wrap;
		word-break: break-word;
		user-select: text;
		-webkit-user-select: text;
	}

	.kb-media-stage {
		display: flex;
		align-items: center;
		justify-content: center;
		min-height: 280px;
		padding: 12px;
	}

	.kb-media-img {
		max-width: 100%;
		max-height: 76vh;
		border-radius: var(--radius-lg);
		object-fit: contain;
	}

	.kb-video {
		max-width: 100%;
		max-height: 76vh;
		border-radius: var(--radius-lg);
		background: #000;
	}

	.kb-audio {
		width: min(420px, 100%);
	}

	.kb-pdf {
		width: 100%;
		height: calc(100vh - 200px);
		min-height: 440px;
		border: 0;
		border-radius: var(--radius-lg);
		background: #fff;
	}

	.kb-media-card {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 12px;
		padding: 28px 24px;
		border-radius: var(--radius-xl);
		background: var(--surface-container-low);
		max-width: 440px;
		width: 100%;
		min-width: 0;
		text-align: center;
	}

	.kb-media-card strong {
		max-width: 100%;
		overflow-wrap: anywhere;
		word-break: break-word;
	}

	.kb-media-icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 52px;
		height: 52px;
		border-radius: var(--radius-lg);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.kb-empty {
		flex: 1;
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 12px;
		padding: 32px 20px;
		text-align: center;
		color: var(--text-secondary);
	}

	.kb-empty h2 {
		margin: 0;
		font-size: 18px;
		font-weight: 600;
		color: var(--text-primary);
	}

	.kb-muted {
		margin: 0;
		font-size: 13px;
		color: var(--text-muted);
	}

	.kb-mobile-back,
	.kb-mobile-only {
		display: none;
	}

	.kb-desktop-toggle {
		display: inline-flex;
	}

	@container wiki (max-width: 720px) {
		.kb-mobile-back,
		.kb-mobile-only {
			display: inline-flex;
		}

		.kb-desktop-toggle {
			display: none;
		}

		.kb-obsidian-btn {
			padding-inline: 0;
			width: var(--btn-h-sm, 34px);
		}

		.kb-obsidian-label {
			display: none;
		}

		.kb-explorer {
			width: 100%;
			transition: none;
		}

		.kb-explorer.is-collapsed {
			width: 100%;
			opacity: 1;
			pointer-events: auto;
		}

		.tree-row {
			min-height: 44px;
			font-size: 14.5px;
		}

		.kb-reader {
			margin: 0;
			border-radius: 0;
		}

		.kb-explorer.is-mobile-hidden,
		.kb-reader.is-mobile-hidden {
			display: none;
		}

		.kb-content {
			padding: 16px 20px 104px;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.kb-explorer,
		.tree-row,
		.kb-search,
		.kb-ver-chip,
		.kb-tag-pill,
		.kb-canvas-link-card {
			transition: none;
		}
	}
</style>
