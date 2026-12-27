<script lang="ts">
	import { onMount } from 'svelte';
	import type { EditorView } from '@codemirror/view';

	interface Props {
		value: string;
		onchange: (next: string) => void;
		placeholder?: string;
		readonly?: boolean;
		minHeight?: string;
	}

	let {
		value,
		onchange,
		placeholder = '',
		readonly = false,
		minHeight = '220px'
	}: Props = $props();

	let hostEl: HTMLDivElement | undefined = $state();
	let view: EditorView | null = null;
	let lastExternalValue = '';
	let ready = $state(false);

	onMount(() => {
		if (!hostEl) return;
		let disposed = false;
		lastExternalValue = value;

		Promise.all([
			import('@codemirror/state'),
			import('@codemirror/view'),
			import('@codemirror/commands'),
			import('@codemirror/lang-markdown')
		]).then(([cmState, cmView, cmCmds, cmMd]) => {
			if (disposed || !hostEl) return;

			const minimalTheme = cmView.EditorView.theme({
				'&': {
					backgroundColor: 'transparent',
					color: 'var(--text-primary)',
					fontSize: 'var(--input-font-size)',
					fontFamily: 'var(--font-sans)'
				},
				'.cm-content': {
					padding: 'var(--cm-content-padding)',
					lineHeight: 'var(--cm-line-height)',
					caretColor: 'var(--text-primary)'
				},
				'.cm-scroller': {
					overflow: 'auto',
					fontFamily: 'var(--font-sans)'
				},
				'&.cm-focused': {
					outline: 'none'
				},
				'.cm-selectionBackground, ::selection': {
					backgroundColor: 'color-mix(in srgb, var(--md-sys-color-primary) 24%, transparent) !important'
				},
				'.cm-placeholder': {
					color: 'var(--text-faint)'
				},
				'.cm-line': {
					padding: '0'
				}
			});

			const state = cmState.EditorState.create({
				doc: value,
				extensions: [
					cmCmds.history(),
					cmMd.markdown(),
					cmView.EditorView.lineWrapping,
					cmView.EditorView.contentAttributes.of({ 'aria-label': 'Content' }),
					minimalTheme,
					cmView.placeholder(placeholder),
					cmState.EditorState.readOnly.of(readonly),
					cmView.keymap.of([...cmCmds.defaultKeymap, ...cmCmds.historyKeymap]),
					cmView.EditorView.updateListener.of((update) => {
						if (update.docChanged) {
							const next = update.state.doc.toString();
							lastExternalValue = next;
							onchange(next);
						}
					})
				]
			});

			view = new cmView.EditorView({
				state,
				parent: hostEl
			});
			ready = true;
		});

		return () => {
			disposed = true;
			view?.destroy();
			view = null;
		};
	});

	$effect(() => {
		if (!view) return;
		if (value !== lastExternalValue && value !== view.state.doc.toString()) {
			lastExternalValue = value;
			view.dispatch({
				changes: { from: 0, to: view.state.doc.length, insert: value }
			});
		}
	});

	/** Inserts text at the active selection/cursor, preserving clean paragraph separation. */
	export function insertText(snippet: string) {
		if (!snippet || readonly) return;
		if (view) {
			const { from, to } = view.state.selection.main;
			const doc = view.state.doc.toString();
			const before = doc.slice(0, from);
			const after = doc.slice(to);
			const prefix = before.length > 0 && !before.endsWith('\n') ? '\n\n' : '';
			const suffix = after.length > 0 && !after.startsWith('\n') ? '\n\n' : '';
			const insert = `${prefix}${snippet}${suffix}`;
			view.dispatch({
				changes: { from, to, insert },
				selection: { anchor: from + insert.length }
			});
			view.focus();
			return;
		}
		const sep = value.length > 0 && !value.endsWith('\n') ? '\n\n' : '';
		onchange(`${value}${sep}${snippet}`);
	}
</script>

<div class="osl-cm-wrap" style:--cm-min-h={minHeight} bind:this={hostEl}>
	{#if !ready}
		<textarea
			class="fallback-ta"
			aria-label="Content"
			rows="8"
			{value}
			{placeholder}
			{readonly}
			oninput={(e) => onchange(e.currentTarget.value)}
		></textarea>
	{/if}
</div>

<style>
	.osl-cm-wrap {
		--cm-content-padding: 16px 20px;
		--cm-line-height: 1.65;
		background: var(--bg-input);
		border-radius: var(--radius-lg);
	}
	.osl-cm-wrap:focus-within {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
		border-radius: var(--radius-lg);
	}
	.osl-cm-wrap :global(.cm-editor) {
		min-height: var(--cm-min-h, 220px);
		max-height: min(440px, 50dvh);
	}
	.fallback-ta {
		width: 100%;
		min-height: var(--cm-min-h, 220px);
		padding: var(--cm-content-padding);
		border: 0;
		border-radius: inherit;
		background: transparent;
		color: var(--text-primary);
		font-size: var(--input-font-size);
		line-height: var(--cm-line-height);
		resize: vertical;
		outline: none;
	}
	.fallback-ta:focus-visible {
		outline: none;
	}
</style>
