<script lang="ts">
	import { untrack } from 'svelte';
	import { journalStore } from '../journal/store.svelte';
	import { appStore } from '../state/store.svelte';
	import JournalHomeView from './journal/JournalHomeView.svelte';
	import JournalWeekView from './journal/JournalWeekView.svelte';
	import SiteFooter from './journal/SiteFooter.svelte';
	import Skeleton from './Skeleton.svelte';
	import ViewLoadError from './ViewLoadError.svelte';

	let { active = true }: { active?: boolean } = $props();

	let lastRefresh = -1;
	let lastEpoch = appStore.vaultEpoch;

	$effect(() => {
		const epoch = appStore.vaultEpoch;
		const refresh = appStore.recordRefreshSignal;
		if (!active) return;
		untrack(() => {
			const epochChanged = epoch !== lastEpoch;
			const force = epochChanged || (lastRefresh !== -1 && refresh !== lastRefresh);
			lastEpoch = epoch;
			lastRefresh = refresh;
			void journalStore.load(force);
		});
	});

	let journal = $derived(journalStore.parsed);
	let weekId = $derived(journalStore.activeWeekId);
	let draftRequest = $derived(journalStore.draftRequest);
</script>

{#if draftRequest && journal}
	<div class="research-view">
		<JournalWeekView
			{journal}
			weekId={draftRequest.weekId}
			isNewDraft={true}
			draftTemplate={draftRequest.template}
			draftSeq={draftRequest.seq}
			onSelectWeek={(id) => journalStore.navigateToWeek(id)}
			onNewWeek={(id, template) => journalStore.startNewWeek(id, template)}
			onCancelDraft={() => journalStore.cancelNewWeek()}
		/>
	</div>
{:else if weekId && journal}
	<div class="research-view">
		<JournalWeekView
			{journal}
			{weekId}
			onSelectWeek={(id) => journalStore.navigateToWeek(id)}
			onNewWeek={(id, template) => journalStore.startNewWeek(id, template)}
		/>
	</div>
{:else if journal}
	<div class="research-view">
		<JournalHomeView
			{journal}
			onSelectWeek={(id) => journalStore.navigateToWeek(id)}
			onNewWeek={() => journalStore.startNewWeek()}
		/>
		<SiteFooter email={journal.data.email} />
	</div>
{:else if journalStore.error}
	<div class="research-view research-state">
		<ViewLoadError name="journal" retry={() => void journalStore.load(true)} />
	</div>
{:else}
	<div class="research-view research-state">
		<Skeleton variant="card" count={2} label="Loading journal" />
	</div>
{/if}

<style>
	.research-view {
		min-width: 0;
		container-type: inline-size;
		container-name: journal;
	}

	.research-state {
		width: min(var(--paper-max-w), 100%);
		margin: 0 auto;
		padding: 24px 16px;
	}
</style>
