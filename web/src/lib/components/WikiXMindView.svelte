<script lang="ts">
	import type { XMindSheet, XMindTopic, XMindWorkbook } from '../api/types';
	import Icon from './Icon.svelte';

	interface Props {
		workbook: XMindWorkbook;
		initialSheet?: string;
		embedded?: boolean;
		resourceUrl: (resource: string) => string;
		onopen?: (target: string) => void;
	}

	let { workbook, initialSheet, embedded = false, resourceUrl, onopen }: Props = $props();

	let sheetIndex = $state(0);
	let mode = $state<'map' | 'outline'>('map');
	let collapsed = $state<Record<string, boolean>>({});
	let zoom = $state(1);
	let panX = $state(0);
	let panY = $state(0);
	let dragging = $state(false);
	let dragOrigin = { x: 0, y: 0, panX: 0, panY: 0 };

	let sheets = $derived(workbook.sheets ?? []);

	$effect(() => {
		const target = initialSheet?.trim().toLowerCase();
		const idx = target ? sheets.findIndex((s) => s.title.toLowerCase() === target) : 0;
		sheetIndex = idx >= 0 ? idx : 0;
		collapsed = {};
		zoom = 1;
		panX = 0;
		panY = 0;
	});

	let activeSheet = $derived<XMindSheet | undefined>(sheets[sheetIndex] ?? sheets[0]);

	function attachedChildren(topic: XMindTopic): XMindTopic[] {
		return (topic.children ?? []).filter((c) => c.kind !== 'detached');
	}

	function detachedChildren(topic: XMindTopic): XMindTopic[] {
		return (topic.children ?? []).filter((c) => c.kind === 'detached');
	}

	function countDescendants(topic: XMindTopic): number {
		let n = 0;
		for (const c of topic.children ?? []) {
			n += 1 + countDescendants(c);
		}
		return n;
	}

	let topicTitles = $derived.by(() => {
		const map = new Map<string, string>();
		const walk = (t?: XMindTopic) => {
			if (!t) return;
			if (t.id) map.set(t.id, t.title || '(untitled)');
			for (const c of t.children ?? []) walk(c);
		};
		walk(activeSheet?.root_topic);
		return map;
	});

	let collapsibleIds = $derived.by(() => {
		const ids: string[] = [];
		const walk = (t: XMindTopic, depth: number) => {
			const kids = depth === 0 ? attachedChildren(t) : (t.children ?? []);
			if (depth > 0 && kids.length > 0) ids.push(t.id);
			for (const c of kids) walk(c, depth + 1);
		};
		if (activeSheet?.root_topic) walk(activeSheet.root_topic, 0);
		return ids;
	});

	let allCollapsed = $derived(
		collapsibleIds.length > 0 && collapsibleIds.every((id) => Boolean(collapsed[id]))
	);

	function toggleTopic(id: string) {
		collapsed = { ...collapsed, [id]: !collapsed[id] };
	}

	function toggleCollapseAll() {
		if (allCollapsed) {
			collapsed = {};
		} else {
			const next: Record<string, boolean> = {};
			for (const id of collapsibleIds) next[id] = true;
			collapsed = next;
		}
	}

	function isExternalHref(href: string): boolean {
		return /^(?:https?:|mailto:)/i.test(href);
	}

	function adjustZoom(delta: number) {
		zoom = Math.max(0.4, Math.min(2, Math.round((zoom + delta) * 100) / 100));
	}

	function resetView() {
		zoom = 1;
		panX = 0;
		panY = 0;
	}

	function handlePointerDown(e: PointerEvent) {
		if (e.button !== 0) return;
		const target = e.target as HTMLElement | null;
		if (target?.closest('a, button, summary, details')) return;
		dragging = true;
		dragOrigin = { x: e.clientX, y: e.clientY, panX, panY };
		(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
	}

	function handlePointerMove(e: PointerEvent) {
		if (!dragging) return;
		panX = dragOrigin.panX + (e.clientX - dragOrigin.x);
		panY = dragOrigin.panY + (e.clientY - dragOrigin.y);
	}

	function handlePointerUp(e: PointerEvent) {
		if (!dragging) return;
		dragging = false;
		try {
			(e.currentTarget as HTMLElement).releasePointerCapture(e.pointerId);
		} catch {
			// Ignore if pointer capture already released.
		}
	}

	function handleWheel(e: WheelEvent) {
		if (!e.ctrlKey && !e.metaKey) return;
		e.preventDefault();
		adjustZoom(e.deltaY < 0 ? 0.1 : -0.1);
	}

	function formatMarker(id: string): string {
		const m = id.toLowerCase();
		if (m.startsWith('priority-')) return `P${m.slice(9)}`;
		if (m === 'task-done') return '✓';
		if (m === 'task-start' || m === 'task-oct' || m === 'task-quarter' || m === 'task-half') return '◐';
		if (m.startsWith('flag-')) return '⚑';
		if (m.startsWith('star-')) return '★';
		return id;
	}
</script>

{#snippet topicBody(topic: XMindTopic)}
	<div class="xmind-node-row">
		{#if topic.markers && topic.markers.length > 0}
			<span class="xmind-markers">
				{#each topic.markers as marker}
					<span class="xmind-marker" title={marker}>{formatMarker(marker)}</span>
				{/each}
			</span>
		{/if}
		{#if topic.kind && topic.kind !== 'detached'}
			<span class="xmind-kind">{topic.kind}</span>
		{/if}
		{#if topic.href && isExternalHref(topic.href)}
			<a
				class="xmind-link"
				href={topic.href}
				target="_blank"
				rel="noopener noreferrer"
			>
				<span>{topic.title || topic.href}</span>
				<Icon name="external" size={12} />
			</a>
		{:else if topic.href && onopen}
			<button
				type="button"
				class="xmind-link"
				onclick={() => onopen?.(topic.href!)}
			>
				<span>{topic.title || topic.href}</span>
			</button>
		{:else}
			<span class="xmind-title">{topic.title || '(untitled)'}</span>
		{/if}
	</div>

	{#if topic.image}
		<img
			class="xmind-img"
			src={resourceUrl(topic.image)}
			alt={topic.title || 'Topic image'}
			loading="lazy"
		/>
	{/if}

	{#if topic.labels && topic.labels.length > 0}
		<div class="xmind-labels">
			{#each topic.labels as label}
				<span class="xmind-label">{label}</span>
			{/each}
		</div>
	{/if}

	{#if topic.notes}
		<details class="xmind-notes">
			<summary class="xmind-notes-toggle">Note</summary>
			<div class="xmind-notes-body">{topic.notes}</div>
		</details>
	{/if}
{/snippet}

{#snippet mapBranch(topic: XMindTopic, depth: number, branchTone: number)}
	{@const kids = depth === 0 ? attachedChildren(topic) : (topic.children ?? [])}
	{@const isFolded = depth > 0 && Boolean(collapsed[topic.id])}
	<div class="xmind-branch" class:is-root={depth === 0} data-tone={branchTone}>
		<div class="xmind-node-wrap">
			<div
				class="xmind-node"
				class:is-root={depth === 0}
				class:is-main={depth === 1}
				class:is-callout={topic.kind === 'callout'}
				class:is-summary={topic.kind === 'summary'}
			>
				{@render topicBody(topic)}
			</div>
			{#if depth > 0 && kids.length > 0}
				<button
					type="button"
					class="xmind-fold-btn tabular"
					aria-expanded={!isFolded}
					aria-label={isFolded ? `Expand ${topic.title || 'branch'}` : `Collapse ${topic.title || 'branch'}`}
					onclick={() => toggleTopic(topic.id)}
				>
					{isFolded ? `+${countDescendants(topic)}` : '−'}
				</button>
			{/if}
		</div>

		{#if kids.length > 0 && !isFolded}
			<ul class="xmind-children" class:is-single={kids.length === 1}>
				{#each kids as child, idx (child.id)}
					<li class="xmind-child">
						{@render mapBranch(child, depth + 1, depth === 0 ? idx % 6 : branchTone)}
					</li>
				{/each}
			</ul>
		{/if}
	</div>
{/snippet}

{#snippet outlineBranch(topic: XMindTopic, depth: number)}
	{@const kids = depth === 0 ? attachedChildren(topic) : (topic.children ?? [])}
	{@const isFolded = depth > 0 && Boolean(collapsed[topic.id])}
	<li class="xmind-outline-item" class:is-root={depth === 0}>
		<div class="xmind-outline-row">
			{#if depth > 0 && kids.length > 0}
				<button
					type="button"
					class="xmind-outline-caret"
					aria-expanded={!isFolded}
					aria-label={isFolded ? `Expand ${topic.title || 'branch'}` : `Collapse ${topic.title || 'branch'}`}
					onclick={() => toggleTopic(topic.id)}
				>
					<Icon name={isFolded ? 'chevron-right' : 'chevron-down'} size={13} />
				</button>
			{:else if depth > 0}
				<span class="xmind-outline-dot" aria-hidden="true"></span>
			{/if}
			<div class="xmind-outline-card" class:is-root={depth === 0}>
				{@render topicBody(topic)}
			</div>
		</div>
		{#if kids.length > 0 && !isFolded}
			<ul class="xmind-outline-list">
				{#each kids as child (child.id)}
					{@render outlineBranch(child, depth + 1)}
				{/each}
			</ul>
		{/if}
	</li>
{/snippet}

<div class="xmind-shell" class:is-embedded={embedded}>
	<div class="xmind-bar">
		<div class="xmind-sheets" role="tablist" aria-label="XMind sheets">
			{#if sheets.length > 1}
				{#each sheets as sheet, idx (sheet.id || idx)}
					<button
						type="button"
						role="tab"
						class="xmind-tab"
						class:is-active={idx === sheetIndex}
						aria-selected={idx === sheetIndex}
						onclick={() => (sheetIndex = idx)}
					>
						{sheet.title}
					</button>
				{/each}
			{/if}
		</div>

		<div class="xmind-controls">
			{#if collapsibleIds.length > 0}
				<button
					type="button"
					class="btn btn-sm btn-subtle"
					onclick={toggleCollapseAll}
				>
					{allCollapsed ? 'Expand all' : 'Collapse all'}
				</button>
			{/if}

			{#if mode === 'map'}
				<div class="xmind-zoom" role="group" aria-label="Zoom controls">
					<button
						type="button"
						class="btn btn-sm btn-icon"
						aria-label="Zoom out"
						onclick={() => adjustZoom(-0.15)}
					>
						<Icon name="minus" size={14} />
					</button>
					<button
						type="button"
						class="btn btn-sm xmind-zoom-pct tabular"
						aria-label="Reset zoom"
						title="Reset zoom and pan"
						onclick={resetView}
					>
						{Math.round(zoom * 100)}%
					</button>
					<button
						type="button"
						class="btn btn-sm btn-icon"
						aria-label="Zoom in"
						onclick={() => adjustZoom(0.15)}
					>
						<Icon name="plus" size={14} />
					</button>
				</div>
			{/if}

			<div class="xmind-mode" role="tablist" aria-label="View mode">
				<button
					type="button"
					role="tab"
					class="xmind-tab"
					class:is-active={mode === 'map'}
					aria-selected={mode === 'map'}
					onclick={() => (mode = 'map')}
				>
					Map
				</button>
				<button
					type="button"
					role="tab"
					class="xmind-tab"
					class:is-active={mode === 'outline'}
					aria-selected={mode === 'outline'}
					onclick={() => (mode = 'outline')}
				>
					Outline
				</button>
			</div>
		</div>
	</div>

	{#if !activeSheet}
		<div class="xmind-empty">Empty XMind workbook</div>
	{:else if mode === 'map'}
		{@const detached = detachedChildren(activeSheet.root_topic)}
		<div
			class="xmind-viewport"
			class:is-dragging={dragging}
			role="region"
			aria-label={`Mind map: ${activeSheet.title}`}
			onpointerdown={handlePointerDown}
			onpointermove={handlePointerMove}
			onpointerup={handlePointerUp}
			onpointercancel={handlePointerUp}
			onwheel={handleWheel}
			ondblclick={resetView}
		>
			<div
				class="xmind-stage"
				style:transform={`translate(${panX}px, ${panY}px) scale(${zoom})`}
			>
				{@render mapBranch(activeSheet.root_topic, 0, 0)}

				{#if detached.length > 0}
					<div class="xmind-detached">
						<div class="xmind-section-label">Floating topics</div>
						<div class="xmind-detached-list">
							{#each detached as topic, idx (topic.id)}
								{@render mapBranch(topic, 1, idx % 6)}
							{/each}
						</div>
					</div>
				{/if}
			</div>
		</div>
	{:else}
		{@const detached = detachedChildren(activeSheet.root_topic)}
		<div class="xmind-outline-wrap">
			<ul class="xmind-outline-list is-top">
				{@render outlineBranch(activeSheet.root_topic, 0)}
			</ul>

			{#if detached.length > 0}
				<div class="xmind-section-label">Floating topics</div>
				<ul class="xmind-outline-list is-top">
					{#each detached as topic (topic.id)}
						{@render outlineBranch(topic, 1)}
					{/each}
				</ul>
			{/if}
		</div>
	{/if}

	{#if activeSheet?.relationships && activeSheet.relationships.length > 0}
		<div class="xmind-rels">
			<div class="xmind-section-label">Relationships</div>
			<div class="xmind-rel-list">
				{#each activeSheet.relationships as rel, idx (rel.id || idx)}
					<span class="xmind-rel-chip">
						<span>{topicTitles.get(rel.end1) ?? rel.end1}</span>
						<span class="xmind-rel-arrow" aria-hidden="true">→</span>
						<span>{topicTitles.get(rel.end2) ?? rel.end2}</span>
						{#if rel.title}
							<span class="xmind-rel-title">({rel.title})</span>
						{/if}
					</span>
				{/each}
			</div>
		</div>
	{/if}
</div>

<style>
	.xmind-shell {
		display: flex;
		flex-direction: column;
		gap: 12px;
		width: 100%;
		min-width: 0;
	}

	.xmind-shell.is-embedded {
		margin: 16px 0;
		padding: 14px;
		border-radius: var(--radius-lg);
		background: var(--surface-container-low);
	}

	.xmind-bar {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		flex-wrap: wrap;
	}

	.xmind-sheets,
	.xmind-controls,
	.xmind-mode,
	.xmind-zoom {
		display: flex;
		align-items: center;
		gap: 4px;
		flex-wrap: wrap;
	}

	.xmind-mode,
	.xmind-zoom {
		padding: 2px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-low);
	}

	.xmind-zoom-pct {
		min-width: 50px;
		padding-inline: 8px;
		font-size: 12px;
	}

	.xmind-tab {
		height: var(--btn-h-sm);
		padding: 0 14px;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-secondary);
		font-size: 13.5px;
		font-weight: 500;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.xmind-tab:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.xmind-tab:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.xmind-tab.is-active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		border-radius: var(--radius-btn-selected-sm);
	}

	.xmind-empty {
		padding: 28px 16px;
		text-align: center;
		font-size: 13px;
		color: var(--text-muted);
	}

	/* Interactive pan/zoom canvas */
	.xmind-viewport {
		position: relative;
		width: 100%;
		min-height: 440px;
		max-height: calc(100vh - 220px);
		overflow: auto;
		padding: 28px 24px;
		border-radius: var(--radius-xl);
		background: var(--surface-container-low);
		cursor: grab;
		touch-action: pan-x pan-y;
	}

	.xmind-shell.is-embedded .xmind-viewport {
		min-height: 300px;
		max-height: 520px;
		background: var(--surface-container);
	}

	.xmind-viewport.is-dragging {
		cursor: grabbing;
		user-select: none;
	}

	.xmind-stage {
		display: inline-flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 28px;
		transform-origin: top left;
		min-width: max-content;
	}

	/* Horizontal mind map tree with pure CSS curved connectors */
	.xmind-branch {
		display: inline-flex;
		align-items: center;
		--branch-line: var(--border-strong, var(--surface-container-highest));
		--branch-accent: var(--accent);
	}

	.xmind-branch[data-tone='0'] { --branch-accent: var(--accent); }
	.xmind-branch[data-tone='1'] { --branch-accent: var(--tone-success, var(--accent)); }
	.xmind-branch[data-tone='2'] { --branch-accent: var(--tone-warning, var(--accent)); }
	.xmind-branch[data-tone='3'] { --branch-accent: var(--tone-info, var(--accent)); }
	.xmind-branch[data-tone='4'] { --branch-accent: var(--tone-danger, var(--accent)); }
	.xmind-branch[data-tone='5'] { --branch-accent: var(--tonal-fg, var(--accent)); }

	.xmind-node-wrap {
		position: relative;
		display: inline-flex;
		align-items: center;
		gap: 6px;
		flex-shrink: 0;
	}

	.xmind-node {
		display: flex;
		flex-direction: column;
		gap: 6px;
		max-width: 300px;
		padding: 9px 14px;
		border-radius: var(--radius-md);
		background: var(--bg-card);
		color: var(--text-primary);
		font-size: 13.5px;
		line-height: 1.45;
		box-shadow: 0 1px 2px color-mix(in srgb, #000 6%, transparent);
		user-select: text;
		-webkit-user-select: text;
	}

	.xmind-node.is-root {
		max-width: 340px;
		padding: 13px 20px;
		border-radius: var(--radius-lg);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 16px;
		font-weight: 600;
	}

	.xmind-node.is-main {
		font-weight: 500;
		font-size: 14px;
		border-left: 3.5px solid var(--branch-accent);
	}

	.xmind-node.is-callout {
		background: var(--tone-warning-bg);
		color: var(--tone-warning-on-container);
	}

	.xmind-node.is-summary {
		background: var(--tone-info-bg);
		color: var(--tone-info-on-container);
	}

	.xmind-fold-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 22px;
		height: 22px;
		padding: 0 6px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high);
		color: var(--text-secondary);
		font-size: 11px;
		font-weight: 600;
		flex-shrink: 0;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.xmind-fold-btn:hover {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.xmind-children {
		position: relative;
		display: flex;
		flex-direction: column;
		list-style: none;
		margin: 0;
		padding: 0 0 0 26px;
	}

	.xmind-children::before {
		content: '';
		position: absolute;
		left: 0;
		top: 50%;
		width: 13px;
		height: 1.5px;
		background: var(--branch-line);
	}

	.xmind-child {
		position: relative;
		display: flex;
		align-items: center;
		padding: 6px 0;
	}

	.xmind-child::before {
		content: '';
		position: absolute;
		left: -13px;
		top: 50%;
		width: 13px;
		height: 1.5px;
		background: var(--branch-line);
	}

	.xmind-child::after {
		content: '';
		position: absolute;
		left: -13px;
		top: 0;
		bottom: 0;
		width: 1.5px;
		background: var(--branch-line);
	}

	.xmind-child:first-child::after {
		top: 50%;
	}

	.xmind-child:last-child::after {
		bottom: 50%;
	}

	.xmind-children.is-single > .xmind-child::after {
		display: none;
	}

	/* Shared topic content styling (used in both Map and Outline modes) */
	.xmind-node-row {
		display: flex;
		align-items: baseline;
		gap: 6px;
		flex-wrap: wrap;
	}

	.xmind-title {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}

	.xmind-link {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		color: var(--accent);
		text-decoration: none;
		font-weight: inherit;
		text-align: left;
		padding: 0;
	}

	.xmind-link:hover {
		text-decoration: underline;
	}

	.xmind-markers {
		display: inline-flex;
		align-items: center;
		gap: 3px;
	}

	.xmind-marker,
	.xmind-kind {
		display: inline-flex;
		align-items: center;
		padding: 1px 6px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high);
		color: var(--text-secondary);
		font-size: 11px;
		font-weight: 600;
	}

	.xmind-labels {
		display: flex;
		flex-wrap: wrap;
		gap: 4px;
	}

	.xmind-label {
		display: inline-flex;
		align-items: center;
		padding: 1px 8px;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 11.5px;
		font-weight: 500;
	}

	.xmind-img {
		max-width: 240px;
		max-height: 180px;
		border-radius: var(--radius-sm);
		object-fit: contain;
	}

	.xmind-notes {
		font-size: 12.5px;
		font-weight: 400;
		color: var(--text-secondary);
	}

	.xmind-notes-toggle {
		cursor: pointer;
		font-size: 11.5px;
		font-weight: 600;
		color: var(--text-muted);
		user-select: none;
	}

	.xmind-notes-body {
		margin-top: 4px;
		padding: 8px 10px;
		border-radius: var(--radius-sm);
		background: var(--surface-container-low);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		line-height: 1.5;
	}

	.xmind-detached {
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding-top: 12px;
	}

	.xmind-detached-list {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}

	.xmind-section-label {
		font-size: 12px;
		font-weight: 600;
		color: var(--text-muted);
	}

	/* Outline mode */
	.xmind-outline-wrap {
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 16px;
		border-radius: var(--radius-xl);
		background: var(--surface-container-low);
	}

	.xmind-shell.is-embedded .xmind-outline-wrap {
		background: var(--surface-container);
	}

	.xmind-outline-list {
		list-style: none;
		margin: 4px 0 0;
		padding: 0 0 0 22px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.xmind-outline-list.is-top {
		padding-left: 0;
		margin-top: 0;
	}

	.xmind-outline-row {
		display: flex;
		align-items: flex-start;
		gap: 6px;
	}

	.xmind-outline-caret {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 24px;
		height: 24px;
		margin-top: 6px;
		border-radius: var(--radius-pill);
		color: var(--text-muted);
		flex-shrink: 0;
	}

	.xmind-outline-caret:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.xmind-outline-dot {
		width: 6px;
		height: 6px;
		margin: 15px 9px 0;
		border-radius: 50%;
		background: var(--text-faint);
		flex-shrink: 0;
	}

	.xmind-outline-card {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 8px 12px;
		border-radius: var(--radius-md);
		background: var(--bg-card);
		font-size: 14px;
		line-height: 1.5;
	}

	.xmind-outline-card.is-root {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 16px;
		font-weight: 600;
		padding: 12px 16px;
	}

	/* Cross-topic relationships footer */
	.xmind-rels {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 12px 16px;
		border-radius: var(--radius-lg);
		background: var(--surface-container-low);
	}

	.xmind-rel-list {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.xmind-rel-chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 4px 10px;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		font-size: 12.5px;
		color: var(--text-primary);
	}

	.xmind-rel-arrow {
		color: var(--accent);
		font-weight: 600;
	}

	.xmind-rel-title {
		color: var(--text-muted);
	}

	@media (prefers-reduced-motion: reduce) {
		.xmind-tab,
		.xmind-fold-btn {
			transition: none;
		}
	}
</style>
