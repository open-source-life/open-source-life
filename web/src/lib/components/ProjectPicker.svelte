<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { popoverKeyboard } from '../keyboard';
	import { popoverLifecycle } from '../popover-lifecycle';
	import { anchoredPopoverStyle } from '../popover-position';
	import { PROJECT_COLORS, type TimeProject } from '../time-tracking';
	import Icon from './Icon.svelte';

	interface Props {
		project: string;
		projectColor: string;
		projects: TimeProject[];
		disabled?: boolean;
		onTintedSurface?: boolean;
		onProjectChange: (name: string, color: string) => void;
		onCreateProject?: (project: TimeProject) => Promise<void> | void;
	}

	let {
		project,
		projectColor,
		projects,
		disabled = false,
		onTintedSurface = false,
		onProjectChange,
		onCreateProject
	}: Props = $props();

	let rootEl: HTMLDivElement | undefined = $state();
	let triggerEl: HTMLButtonElement | undefined = $state();
	let popoverEl: HTMLDivElement | undefined = $state();
	let popoverStyle = $state('');
	let open = $state(false);
	let projectSearch = $state('');
	let newProjectColor = $state<string>(PROJECT_COLORS[0]);
	let searchInputEl: HTMLInputElement | undefined = $state();

	let filteredProjects = $derived.by(() => {
		const q = projectSearch.trim().toLocaleLowerCase();
		if (!q) return projects;
		return projects.filter((p) => p.name.toLocaleLowerCase().includes(q));
	});

	let exactProjectMatch = $derived.by(() => {
		const q = projectSearch.trim().toLocaleLowerCase();
		if (!q) return true;
		return projects.some((p) => p.name.toLocaleLowerCase() === q);
	});

	function updatePosition() {
		if (!open) return;
		popoverStyle = anchoredPopoverStyle(triggerEl, popoverEl, {
			align: 'left',
			gap: 8,
			fallbackWidth: 272,
			fallbackHeight: 280
		});
	}

	onMount(() =>
		popoverLifecycle({
			isOpen: () => open,
			anchor: () => rootEl,
			popover: () => popoverEl,
			dismiss: () => (open = false),
			reposition: updatePosition
		})
	);

	async function toggle() {
		if (disabled) return;
		open = !open;
		if (open) {
			projectSearch = '';
			newProjectColor = PROJECT_COLORS[projects.length % PROJECT_COLORS.length];
			await tick();
			updatePosition();
			searchInputEl?.focus();
		}
	}

	function selectProject(name: string, color: string) {
		onProjectChange(name, color);
		open = false;
	}

	async function createAndSelectProject() {
		const name = projectSearch.trim();
		if (!name) return;
		const color = newProjectColor;
		await onCreateProject?.({ name, color });
		onProjectChange(name, color);
		projectSearch = '';
		open = false;
	}
</script>

<div bind:this={rootEl} class="project-picker">
	<button
		bind:this={triggerEl}
		type="button"
		class="project-pill"
		class:is-set={Boolean(project)}
		class:is-open={open}
		class:on-tinted={onTintedSurface}
		aria-expanded={open}
		aria-label={project ? `Project: ${project}` : 'Select project'}
		{disabled}
		onclick={() => void toggle()}
	>
		{#if project}
			<span class="proj-dot" style:background={projectColor || PROJECT_COLORS[0]}></span>
			<span class="project-pill-text">{project}</span>
		{:else}
			<Icon name="plus" size={14} />
			<span class="project-pill-text">Project</span>
		{/if}
	</button>

	{#if open}
		<div
			bind:this={popoverEl}
			class="project-popover"
			style={popoverStyle}
			role="dialog"
			aria-label="Choose project"
			use:popoverKeyboard={{ dismiss: () => (open = false), trigger: () => triggerEl }}
		>
			<input
				bind:this={searchInputEl}
				type="text"
				class="input project-search"
				placeholder="Find or create project…"
				maxlength="120"
				bind:value={projectSearch}
				onkeydown={(e) => {
					if (e.key === 'Enter' && projectSearch.trim()) {
						e.preventDefault();
						if (filteredProjects.length === 1 && exactProjectMatch) {
							selectProject(filteredProjects[0].name, filteredProjects[0].color);
						} else if (!exactProjectMatch) {
							void createAndSelectProject();
						}
					}
				}}
			/>

			<div class="project-list">
				<button
					type="button"
					class="project-option"
					class:is-selected={!project}
					onclick={() => selectProject('', '')}
				>
					<span class="proj-dot is-empty"></span>
					<span class="project-opt-label">No project</span>
					{#if !project}
						<Icon name="check" size={14} />
					{/if}
				</button>

				{#each filteredProjects as p (p.name)}
					{@const selected = project.toLocaleLowerCase() === p.name.toLocaleLowerCase()}
					<button
						type="button"
						class="project-option"
						class:is-selected={selected}
						onclick={() => selectProject(p.name, p.color)}
					>
						<span class="proj-dot" style:background={p.color}></span>
						<span class="project-opt-label">{p.name}</span>
						{#if selected}
							<Icon name="check" size={14} />
						{/if}
					</button>
				{/each}
			</div>

			{#if projectSearch.trim() && !exactProjectMatch}
				<div class="create-project-box">
					<div class="swatch-row" role="radiogroup" aria-label="Project color">
						{#each PROJECT_COLORS as color (color)}
							<button
								type="button"
								class="swatch"
								class:is-selected={newProjectColor === color}
								style:background={color}
								aria-label={`Color ${color}`}
								aria-pressed={newProjectColor === color}
								onclick={() => (newProjectColor = color)}
							></button>
						{/each}
					</div>
					<button
						type="button"
						class="btn btn-sm btn-primary create-proj-btn"
						onclick={() => void createAndSelectProject()}
					>
						<Icon name="plus" size={14} />
						<span>Create “{projectSearch.trim()}”</span>
					</button>
				</div>
			{/if}
		</div>
	{/if}
</div>

<style>
	.project-picker {
		position: relative;
		display: inline-flex;
		min-width: 0;
		max-width: 100%;
	}

	.project-pill {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		min-height: var(--btn-h-sm);
		max-width: 220px;
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-input);
		color: var(--text-secondary);
		font-size: 14px;
		font-weight: 500;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.project-pill:hover:not(:disabled) {
		background: var(--bg-hover);
		color: var(--text-primary);
	}

	.project-pill:active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.project-pill.is-set {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.project-pill.on-tinted {
		background: color-mix(in srgb, var(--md-sys-color-on-primary-container) 12%, transparent);
		color: var(--md-sys-color-on-primary-container);
	}

	.project-pill.on-tinted:hover:not(:disabled) {
		background: color-mix(in srgb, var(--md-sys-color-on-primary-container) 18%, transparent);
		color: var(--md-sys-color-on-primary-container);
	}

	.project-pill.on-tinted:active:not(:disabled) {
		background: color-mix(in srgb, var(--md-sys-color-on-primary-container) 24%, transparent);
		color: var(--md-sys-color-on-primary-container);
	}

	.project-pill.is-open {
		border-radius: var(--radius-btn-selected-sm);
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.project-pill.is-open:focus-visible {
		outline-offset: var(--focus-ring-offset);
	}

	.project-pill-text {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.proj-dot {
		width: 10px;
		height: 10px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.proj-dot.is-empty {
		box-shadow: inset 0 0 0 1.5px color-mix(in srgb, currentColor 55%, transparent);
		background: transparent;
	}

	.project-popover {
		position: fixed;
		z-index: 130;
		width: min(272px, calc(100vw - 24px));
		max-height: calc(100dvh - 16px);
		overflow: auto;
		padding: 12px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--surface-container-high);
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.project-search {
		height: 40px;
		min-height: 40px;
		padding: 0 14px;
		font-size: 14px;
		width: 100%;
		background: var(--bg-card);
		border-radius: var(--radius-pill);
	}

	.project-list {
		display: flex;
		flex-direction: column;
		gap: 2px;
		max-height: 216px;
		overflow-y: auto;
	}

	.project-option {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		min-height: 40px;
		padding: 8px 12px;
		border: 0;
		border-radius: var(--radius-md);
		background: transparent;
		color: var(--text-primary);
		font-size: 14px;
		text-align: left;
		transition: background var(--motion-effect-fast), border-radius var(--motion-shape);
	}

	.project-option:hover {
		background: var(--state-hover);
	}

	.project-option:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.project-option.is-selected {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-weight: 600;
	}

	.project-opt-label {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.create-project-box {
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding: 10px;
		border-radius: var(--radius-md);
		background: var(--bg-card);
	}

	.swatch-row {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}

	.swatch {
		width: 22px;
		height: 22px;
		border-radius: 50%;
		border: 0;
		padding: 0;
		transition: transform var(--motion-spatial-fast);
	}

	.swatch.is-selected {
		box-shadow: 0 0 0 2px var(--bg-card), 0 0 0 4px var(--text-primary);
		transform: scale(1.08);
	}

	.create-proj-btn {
		width: 100%;
		justify-content: center;
	}
</style>
