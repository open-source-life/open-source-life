<script lang="ts">
	import { autosize } from '$lib/journal/autosize';
	import {
		createDraftFromWeek,
		deleteWeekHypothesis,
		saveWeekDraft
	} from '$lib/journal/editor';
	import {
		DAY_MS,
		weekRange,
		type ParsedJournal
	} from '$lib/journal/model';
	import { writeClipboard } from '$lib/journal/prompt';
	import { appStore } from '$lib/state/store.svelte';
	import ConfirmSheet from '../ConfirmSheet.svelte';
	import Icon from '../Icon.svelte';
	import FloatingSaveBar from './FloatingSaveBar.svelte';
	import HypothesisArchive from './HypothesisArchive.svelte';
	import MetricCard from './MetricCard.svelte';
	import ObservationDialog, { type JournalDialogState } from './ObservationDialog.svelte';
	import OpenSourceLifeSection from './OpenSourceLifeSection.svelte';

	interface Props {
		journal: ParsedJournal;
		onSelectWeek: (id: string) => void;
		onNewWeek?: () => void;
	}

	let { journal, onSelectWeek, onNewWeek }: Props = $props();

	let dialog = $state<JournalDialogState>(null);
	let exitSheet: ConfirmSheet | undefined = $state();
	let heroTitle = $state('');
	let heroPrediction = $state('');
	let heroSaving = $state(false);
	let heroError = $state('');
	let heroPredictionEl: HTMLTextAreaElement | undefined = $state();

	let latest = $derived(journal.latest);
	let latestIndex = $derived(latest ? journal.weeks.findIndex((w) => w.id === latest.id) : -1);
	let previousWeek = $derived(latestIndex >= 0 ? journal.weeks[latestIndex + 1] : undefined);
	let priorMetrics = $derived(
		latest && previousWeek && previousWeek.start === latest.start - 7 * DAY_MS ? previousWeek.metrics : []
	);

	let lastHeroSync = '';
	$effect(() => {
		const key = latest ? `${latest.id}:${latest.title}:${latest.hypothesis}` : 'none';
		if (key === lastHeroSync) return;
		lastHeroSync = key;
		heroTitle = latest?.title ?? '';
		heroPrediction = latest?.hypothesis ?? '';
		heroError = '';
	});

	let heroDirty = $derived(
		Boolean(
			appStore.canEdit &&
				latest &&
				(heroTitle.trim() !== latest.title.trim() ||
					heroPrediction.trim() !== latest.hypothesis.trim())
		)
	);

	function handleHeroTitleKeydown(event: KeyboardEvent) {
		if (event.key === 'Enter' && !event.isComposing) {
			event.preventDefault();
			heroPredictionEl?.focus();
		}
	}

	function discardHeroEdits() {
		if (!latest || heroSaving) return;
		heroTitle = latest.title;
		heroPrediction = latest.hypothesis;
		heroError = '';
	}

	async function saveHeroEdits(): Promise<boolean> {
		if (!latest || heroSaving) return false;
		heroError = '';
		heroSaving = true;
		try {
			const draft = createDraftFromWeek(latest.id, journal.data);
			draft.title = heroTitle;
			draft.hypothesis = heroPrediction;
			await saveWeekDraft(draft, journal.data);
			return true;
		} catch (err) {
			heroError = appStore.describeError(err);
			return false;
		} finally {
			heroSaving = false;
		}
	}

	function guardHeroLeave(proceed: () => void) {
		if (heroDirty) {
			exitSheet?.requestExit(() => {
				discardHeroEdits();
				proceed();
			});
			return;
		}
		proceed();
	}

	async function handleDeleteWeek(weekId: string) {
		await deleteWeekHypothesis(weekId);
	}

	async function copyUrl(url: string) {
		if (await writeClipboard(url)) {
			appStore.notify('Link copied', 'success');
		} else {
			dialog = { kind: 'copy-fallback', title: 'Copy text', text: url };
		}
	}

	function handleOpenDetails(event: MouseEvent) {
		if (!latest || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
		event.preventDefault();
		const id = latest.id;
		guardHeroLeave(() => onSelectWeek(id));
	}

	function scrollToArchive() {
		const el = document.getElementById('history');
		el?.scrollIntoView({ behavior: 'smooth', block: 'start' });
		el?.focus({ preventScroll: true });
	}
</script>

<div class="journal-home">
	{#if latest}
		<article id="week" class="hero-article" aria-labelledby="heading">
			<div class="period">
				<strong id="week-label">{journal.label}</strong>
				<span class="week-meta">
					<button
						type="button"
						class="week-id"
						title="Copy link"
						aria-label="Copy link to hypothesis {latest.id}"
						onclick={() => void copyUrl(latest.url)}
					>
						<span>
							{latest.id}
							<span class="copy-ico" aria-hidden="true"><Icon name="copy" size={14} /></span>
						</span>
					</button>
					<time datetime={latest.id.toUpperCase()}>{weekRange(latest.start)}</time>
				</span>
			</div>

			{#if appStore.canEdit}
				<div id="heading" class="editable-heading" class:long={heroTitle.length > 96}>
					<textarea
						class="wysiwyg-input wysiwyg-title"
						rows="1"
						aria-label="Hypothesis title"
						placeholder="Hypothesis title"
						bind:value={heroTitle}
						use:autosize={heroTitle}
						onkeydown={handleHeroTitleKeydown}
					></textarea>
				</div>
				<textarea
					bind:this={heroPredictionEl}
					class="wysiwyg-input prediction"
					rows="1"
					aria-label="Prediction"
					placeholder="What do you predict will happen?"
					bind:value={heroPrediction}
					use:autosize={heroPrediction}
				></textarea>
			{:else}
				<h1 id="heading" class:long={latest.title.length > 96}>{latest.title}</h1>
				<p class="prediction">{latest.hypothesis}</p>
			{/if}

			<div class="cards" role="group" aria-label="Daily measurements">
				{#each latest.metrics as metric, idx (metric.key)}
					<MetricCard
						{metric}
						prior={priorMetrics.find((p) => p.key === metric.key)}
						days={journal.data.days}
						secondary={idx > 0}
					/>
				{/each}
			</div>

			<div class="study-actions">
				<a id="details-link" class="action-btn primary" href="/{latest.id}/" onclick={handleOpenDetails}>
					<span>Details</span>
					<Icon name="arrow-right" size={20} />
				</a>
				<button type="button" class="action-btn tinted" onclick={scrollToArchive}>
					<span>
						{journal.weeks.length === 1 ? 'All hypotheses' : `All ${journal.weeks.length} hypotheses`}
					</span>
					<Icon name="arrow-down" size={20} />
				</button>
				{#if appStore.canEdit && onNewWeek}
					<button type="button" class="action-btn subtle" onclick={() => guardHeroLeave(() => onNewWeek?.())}>
						<Icon name="plus" size={18} />
						<span>New</span>
					</button>
				{/if}
			</div>
		</article>
	{:else}
		<section id="week" class="empty-hero" aria-labelledby="heading">
			<h1 id="heading">Start your first weekly hypothesis</h1>
			<p class="prediction">
				Write a prediction, follow a method, and track daily readings.
			</p>
			{#if appStore.canEdit && onNewWeek}
				<div class="study-actions">
					<button type="button" class="action-btn primary" onclick={() => onNewWeek?.()}>
						<Icon name="plus" size={18} />
						<span>New hypothesis</span>
					</button>
				</div>
			{/if}
		</section>
	{/if}

	<FloatingSaveBar
		visible={heroDirty}
		saving={heroSaving}
		saveLabel="Save"
		discardLabel="Discard"
		statusLabel="Unsaved changes"
		error={heroError}
		onSave={() => void saveHeroEdits()}
		onDiscard={discardHeroEdits}
	/>

	<OpenSourceLifeSection />

	<HypothesisArchive
		weeks={journal.weeks}
		today={journal.today}
		onSelectWeek={(id) => guardHeroLeave(() => onSelectWeek(id))}
		onCopyUrl={(url) => void copyUrl(url)}
		onNewWeek={appStore.canEdit && onNewWeek ? () => guardHeroLeave(() => onNewWeek?.()) : undefined}
		onDeleteWeek={appStore.canEdit ? handleDeleteWeek : undefined}
	/>
</div>

<ObservationDialog state={dialog} onClose={() => (dialog = null)} />

<ConfirmSheet
	bind:this={exitSheet}
	guardId="hypothesis"
	active={heroDirty}
	title="Unsaved hypothesis changes"
	message="You have unsaved changes to this hypothesis. Discard and leave?"
	dirty={true}
	onDefaultDiscard={discardHeroEdits}
/>

<style>
	.journal-home {
		display: flex;
		flex-direction: column;
		gap: clamp(36px, 6cqi, 76px);
		width: min(var(--paper-max-w), 100%);
		min-width: 0;
		margin: 0 auto;
		padding: 28px 20px 40px;
		color: var(--text-primary);
	}

	@container journal (min-width: 600px) {
		.journal-home {
			padding: 44px clamp(24px, 4cqi, 48px) 56px;
		}
	}

	.hero-article,
	.empty-hero {
		min-width: 0;
	}

	.empty-hero {
		padding: clamp(24px, 5cqi, 48px);
		border-radius: var(--radius-xl);
		background: var(--bg-card);
	}

	.empty-hero h1 {
		margin-top: 0;
	}

	.period,
	.week-meta {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px 16px;
	}

	.period {
		column-gap: 20px;
		font-size: clamp(0.875rem, 2.5cqi, 1.0625rem);
	}

	#week-label {
		color: var(--osl-primary, var(--tone-accent));
		font-size: 1.06em;
		font-weight: 630;
	}

	.week-meta time {
		color: var(--text-muted);
	}

	.week-id {
		display: inline-flex;
		padding: 0;
		border: 0;
		border-radius: 12px;
		background: transparent;
		color: var(--md-sys-color-on-primary-container, var(--tone-accent-on-container));
		font: inherit;
		font-size: 0.8125rem;
		font-weight: 580;
		font-variant-numeric: tabular-nums;
		cursor: pointer;
	}

	.week-id > span {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		min-height: 32px;
		padding: 4px 10px;
		border-radius: 12px;
		background: var(--md-sys-color-primary-container, var(--tone-accent-surface));
	}

	.week-id:hover > span {
		background: var(--tone-accent-bg-hover);
	}

	.copy-ico {
		display: none;
	}

	.week-id:hover .copy-ico,
	.week-id:focus-visible .copy-ico {
		display: inline-flex;
	}

	h1,
	.editable-heading {
		margin: 16px 0 0;
		max-width: 26ch;
		font-size: clamp(1.75rem, 1.25rem + 3cqi, 3.75rem);
		font-weight: 600;
		line-height: 1.1;
		letter-spacing: -0.035em;
		text-wrap: balance;
		user-select: text;
	}

	h1.long,
	.editable-heading.long {
		font-size: clamp(1.625rem, 1.15rem + 2cqi, 2.85rem);
		max-width: 42ch;
		line-height: 1.18;
	}

	.editable-heading {
		max-width: none;
	}

	.wysiwyg-input {
		display: block;
		width: calc(100% + 20px);
		margin-inline: -10px;
		padding: 4px 10px;
		border: 0;
		border-radius: var(--radius-sm);
		background: transparent;
		color: inherit;
		font: inherit;
		letter-spacing: inherit;
		line-height: inherit;
		resize: none;
		overflow: hidden;
		transition:
			background var(--motion-effect-fast),
			box-shadow var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.wysiwyg-input::placeholder {
		color: var(--text-faint);
		font-weight: 450;
	}

	.wysiwyg-input:hover {
		background: var(--state-hover);
	}

	.wysiwyg-input:focus {
		outline: none;
		background: var(--bg-card);
		border-radius: var(--radius-md);
		box-shadow: inset 0 0 0 2px var(--md-sys-color-primary);
	}

	.wysiwyg-title {
		max-width: calc(26ch + 20px);
	}

	.editable-heading.long .wysiwyg-title {
		max-width: calc(42ch + 20px);
	}

	.prediction {
		margin: 18px 0 0;
		max-width: 60ch;
		font-size: clamp(1rem, 0.92rem + 0.5cqi, 1.375rem);
		line-height: 1.5;
		letter-spacing: -0.008em;
		color: var(--text-secondary);
		text-wrap: pretty;
		white-space: pre-line;
		user-select: text;
	}

	textarea.prediction {
		margin: 14px -10px 0;
		max-width: calc(60ch + 20px);
	}

	.cards {
		display: flex;
		flex-wrap: wrap;
		gap: 20px;
		margin-top: 24px;
	}

	.study-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 12px;
		margin-top: 24px;
	}

	.action-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		min-height: var(--btn-h-md);
		padding: 0 24px;
		border: 0;
		border-radius: var(--radius-pill);
		font: inherit;
		font-size: 1rem;
		font-weight: 580;
		text-decoration: none;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.action-btn:active {
		border-radius: var(--radius-btn-pressed-md);
		transform: scale(0.97);
	}

	.action-btn.primary {
		background: var(--osl-primary, var(--btn-primary-bg));
		color: var(--osl-on-primary, var(--btn-primary-fg));
	}

	.action-btn.primary:hover {
		background: var(--btn-primary-hover);
	}

	.action-btn.tinted {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.action-btn.tinted:hover {
		background: var(--tonal-bg-hover);
	}

	.action-btn.subtle {
		background: var(--bg-card);
		color: var(--text-primary);
	}

	.action-btn.subtle:hover {
		background: var(--bg-card-hover);
	}

	.action-btn.subtle:active {
		background: var(--bg-card-active);
	}
</style>
