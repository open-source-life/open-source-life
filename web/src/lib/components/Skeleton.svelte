<script lang="ts">
	export type SkeletonVariant =
		| 'rows'
		| 'chips'
		| 'feed'
		| 'columns'
		| 'card'
		| 'collection-rows'
		| 'search-rows'
		| 'detail'
		| 'history-rows';

	interface Props {
		variant?: SkeletonVariant;
		count?: number;
		label?: string;
	}

	let { variant = 'rows', count = 4, label = 'Loading' }: Props = $props();
	const widths = [74, 58, 84, 62, 78, 52];
	const chipWidths = [46, 68, 88, 66, 98, 64];
	const feedCards = [
		{ time: 62, stream: 84, title: 76, sub1: 92, sub2: 56, art: false },
		{ time: 94, stream: 72, title: 64, sub1: 80, sub2: 0, art: true },
		{ time: 58, stream: 96, title: 82, sub1: 0, sub2: 0, art: false },
		{ time: 88, stream: 68, title: 70, sub1: 86, sub2: 44, art: false }
	];
	const colCards = [
		[
			{ top: 14, h: 74, w: 78 },
			{ top: 26, h: 64, w: 62 },
			{ top: 34, h: 86, w: 84 }
		],
		[
			{ top: 46, h: 92, w: 72 },
			{ top: 22, h: 58, w: 66 }
		],
		[
			{ top: 8, h: 62, w: 82 },
			{ top: 38, h: 80, w: 68 },
			{ top: 24, h: 66, w: 74 }
		]
	];
</script>

<div class="sk sk-{variant}" role="status" aria-label={label}>
	{#if variant === 'feed'}
		<div class="sk-feed-date">
			<span class="sk-bar" style:width="116px" style:height="19px"></span>
			<span class="sk-bar sk-soft" style:width="68px" style:height="13px"></span>
		</div>
		{#each Array(count) as _, i}
			{@const item = feedCards[i % feedCards.length]}
			<article class="sk-feed-card">
				<div class="sk-feed-meta">
					<span class="sk-bar sk-pill sk-time-badge" style:width={`${item.time}px`} style:height="24px"></span>
					<span class="sk-dot sk-dot-sm"></span>
					<span class="sk-bar sk-soft" style:width={`${item.stream}px`} style:height="13px"></span>
				</div>
				<div class="sk-feed-body" class:has-art={item.art}>
					<div class="sk-feed-copy">
						<span class="sk-bar" style:width={`${item.title}%`} style:height="18px"></span>
						{#if item.sub1}
							<span class="sk-bar sk-soft" style:width={`${item.sub1}%`} style:height="13px"></span>
						{/if}
						{#if item.sub2}
							<span class="sk-bar sk-soft" style:width={`${item.sub2}%`} style:height="13px"></span>
						{/if}
					</div>
					{#if item.art}
						<span class="sk-bar sk-feed-art"></span>
					{/if}
				</div>
			</article>
		{/each}
	{:else if variant === 'columns'}
		<div class="sk-cols-rail">
			<div class="sk-cols-corner"></div>
			<div class="sk-cols-hours">
				{#each Array(7) as _}
					<span class="sk-bar sk-soft" style:width="32px" style:height="11px"></span>
				{/each}
			</div>
		</div>
		<div class="sk-cols-grid">
			{#each Array(count) as _, i}
				{@const cards = colCards[i % colCards.length]}
				<div class="sk-col">
					<div class="sk-col-head">
						<span class="sk-dot sk-dot-sm"></span>
						<span class="sk-bar" style:width={`${64 + (i % 3) * 20}px`} style:height="14px"></span>
					</div>
					<div class="sk-col-body">
						{#each cards as card}
							<div class="sk-col-card" style:margin-top={`${card.top}px`} style:min-height={`${card.h}px`}>
								<span class="sk-bar sk-soft" style:width="42px" style:height="10px"></span>
								<span class="sk-bar" style:width={`${card.w}%`} style:height="13px"></span>
								{#if card.h >= 74}
									<span class="sk-bar sk-soft" style:width={`${Math.max(40, card.w - 22)}%`} style:height="11px"></span>
								{/if}
							</div>
						{/each}
					</div>
				</div>
			{/each}
		</div>
	{:else if variant === 'chips'}
		{#each Array(count) as _, i}
			<span class="sk-bar sk-chip" style:width={`${chipWidths[i % chipWidths.length]}px`}></span>
		{/each}
	{:else if variant === 'collection-rows'}
		<div class="sk-col-rows">
			{#each Array(count) as _, i}
				<div class="sk-col-item">
					<div class="sk-meta-row sk-between">
						<span class="sk-bar" style:width={`${widths[i % widths.length]}%`} style:height="15px"></span>
						{#if i % 3 === 0}
							<span class="sk-bar sk-pill sk-soft" style:width="52px" style:height="22px"></span>
						{/if}
					</div>
					<span class="sk-bar sk-soft sk-right" style:width="96px" style:height="12px"></span>
				</div>
			{/each}
		</div>
	{:else if variant === 'search-rows'}
		{#each Array(count) as _, i}
			<div class="sk-search-item">
				<div class="sk-meta-row sk-between">
					<div class="sk-meta-row">
						<span class="sk-dot sk-dot-sm"></span>
						<span class="sk-bar sk-soft" style:width={`${62 + (i % 3) * 16}px`} style:height="12px"></span>
					</div>
					<span class="sk-bar sk-pill sk-soft" style:width="88px" style:height="22px"></span>
				</div>
				<span class="sk-bar" style:width={`${widths[i % widths.length]}%`} style:height="15px"></span>
				{#if i % 2 === 0}
					<span class="sk-bar sk-soft" style:width={`${widths[(i + 2) % widths.length]}%`} style:height="13px"></span>
				{/if}
			</div>
		{/each}
	{:else if variant === 'detail'}
		<span class="sk-bar sk-pill" style:width="82px" style:height="30px"></span>
		<div class="sk-meta-row sk-between">
			<span class="sk-bar" style:width="68%" style:height="24px"></span>
			<span class="sk-bar sk-pill sk-soft" style:width="66px" style:height="32px"></span>
		</div>
		<span class="sk-bar sk-pill sk-soft" style:width="148px" style:height="24px"></span>
		<div class="sk-detail-body">
			<span class="sk-bar sk-soft" style:width="96%" style:height="14px"></span>
			<span class="sk-bar sk-soft" style:width="88%" style:height="14px"></span>
			<span class="sk-bar sk-soft" style:width="72%" style:height="14px"></span>
		</div>
		<div class="sk-detail-body">
			<span class="sk-bar sk-soft" style:width="92%" style:height="14px"></span>
			<span class="sk-bar sk-soft" style:width="60%" style:height="14px"></span>
		</div>
	{:else if variant === 'history-rows'}
		{#each Array(count) as _, i}
			<div class="sk-hist-row">
				<div class="sk-meta-row sk-between">
					<span class="sk-bar sk-pill sk-soft" style:width={`${54 + (i % 2) * 18}px`} style:height="20px"></span>
					<span class="sk-bar sk-soft" style:width="104px" style:height="12px"></span>
				</div>
				<div class="sk-meta-row">
					<span class="sk-bar sk-pill sk-soft" style:width="82px" style:height="18px"></span>
					<span class="sk-bar sk-soft" style:width={`${96 + (i % 3) * 18}px`} style:height="11px"></span>
				</div>
			</div>
		{/each}
	{:else if variant === 'card'}
		<div class="sk-card-stack">
			{#each Array(count === 4 ? 1 : count) as _}
				<div class="sk-card-block">
					<div class="sk-meta-row sk-between">
						<span class="sk-bar" style:width="60%" style:height="16px"></span>
						<span class="sk-bar sk-pill sk-soft" style:width="56px" style:height="22px"></span>
					</div>
					<span class="sk-bar sk-soft" style:width="84%" style:height="13px"></span>
					<span class="sk-bar sk-soft" style:width="48%" style:height="13px"></span>
				</div>
			{/each}
		</div>
	{:else}
		{#each Array(count) as _, i}
			<div class="sk-row">
				<span class="sk-dot sk-dot-sm"></span>
				<div class="sk-row-lines">
					<span class="sk-bar" style:width={`${widths[i % widths.length]}%`} style:height="14px"></span>
					{#if i % 2 === 0}
						<span class="sk-bar sk-soft" style:width={`${Math.max(34, widths[(i + 1) % widths.length] - 24)}%`} style:height="11px"></span>
					{/if}
				</div>
				<span class="sk-bar sk-pill sk-soft" style:width="48px" style:height="20px"></span>
			</div>
		{/each}
	{/if}
</div>

<style>
	.sk {
		--sk-base: color-mix(in srgb, currentColor 8%, transparent);
		--sk-shine: color-mix(in srgb, currentColor 15%, transparent);
		--sk-soft-base: color-mix(in srgb, currentColor 5%, transparent);
		--sk-soft-shine: color-mix(in srgb, currentColor 11%, transparent);
		width: 100%;
		min-width: 0;
		color: var(--text-primary);
	}

	.sk-bar,
	.sk-dot {
		display: block;
		border-radius: var(--radius-xs);
		background: linear-gradient(90deg, var(--sk-base) 0%, var(--sk-shine) 50%, var(--sk-base) 100%);
		background-size: 200% 100%;
		animation: sk-shimmer 1.5s ease-in-out infinite;
	}

	.sk-soft {
		background: linear-gradient(90deg, var(--sk-soft-base) 0%, var(--sk-soft-shine) 50%, var(--sk-soft-base) 100%);
		background-size: 200% 100%;
	}

	.sk-pill {
		border-radius: var(--radius-pill);
	}

	.sk-dot {
		width: 10px;
		height: 10px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.sk-dot-sm {
		width: 8px;
		height: 8px;
	}

	.sk-meta-row {
		display: flex;
		align-items: center;
		gap: 8px;
		min-width: 0;
	}

	.sk-between {
		justify-content: space-between;
	}

	.sk-right {
		align-self: flex-end;
	}

	@keyframes sk-shimmer {
		0% {
			background-position: 100% 0;
		}
		100% {
			background-position: -100% 0;
		}
	}

	/* Timeline Feed variant: mirrors TimelineFeed.svelte + FeedCard.svelte */
	.sk-feed {
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.sk-feed-date {
		position: relative;
		display: inline-flex;
		align-items: center;
		gap: 10px;
		align-self: flex-start;
		margin: 4px 0 0;
		padding: 6px 14px 6px 0;
	}

	.sk-feed-date::before {
		content: '';
		position: absolute;
		top: 50%;
		left: calc(-1 * var(--rail-gap, 18px) - 4px);
		width: 10px;
		height: 10px;
		border-radius: 50%;
		background: var(--sk-shine);
		transform: translateY(-50%);
	}

	.sk-feed-card {
		display: flex;
		flex-direction: column;
		padding: 16px;
		border-radius: var(--radius-xl);
		background: var(--bg-card);
	}

	.sk-feed-meta {
		display: flex;
		align-items: center;
		gap: 6px;
		min-height: 32px;
		margin-bottom: 10px;
	}

	.sk-time-badge {
		border-radius: var(--radius-pill);
	}

	.sk-feed-body {
		display: flex;
		align-items: flex-start;
		gap: 14px;
	}

	.sk-feed-copy {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.sk-feed-art {
		flex-shrink: 0;
		width: 64px;
		height: 64px;
		border-radius: var(--radius-sm);
	}

	/* Chips variant: mirrors Chip.svelte */
	.sk-chips {
		display: flex;
		align-items: center;
		gap: 6px;
		width: auto;
	}

	.sk-chip {
		flex-shrink: 0;
		height: var(--btn-h-sm);
		border-radius: var(--radius-pill);
	}

	/* Collection rows: mirrors CollectionView.svelte .item-row */
	.sk-col-rows,
	.sk-search-rows,
	.sk-history-rows,
	.sk-rows {
		display: flex;
		flex-direction: column;
	}

	.sk-hist-row {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 10px 12px;
	}

	.sk-col-item {
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 8px;
		min-height: 56px;
		padding: 16px 18px;
	}

	.sk-col-item + .sk-col-item,
	.sk-search-item + .sk-search-item,
	.sk-hist-row + .sk-hist-row,
	.sk-row + .sk-row {
		border-top: 1px solid var(--border-subtle);
	}

	/* Search rows: mirrors SearchView.svelte .result-card */
	.sk-search-item {
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 8px;
		min-height: 64px;
		padding: 16px 18px;
	}

	/* Today rows: mirrors TodayView.svelte .today-card */
	.sk-today-item {
		display: flex;
		align-items: flex-start;
		gap: 14px;
		padding: 16px 18px;
	}

	.sk-check-box {
		flex-shrink: 0;
		width: 26px;
		height: 26px;
		margin-top: 1px;
		border-radius: var(--radius-sm);
		border: 2px solid var(--sk-base);
	}

	.sk-today-body {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	/* Detail view: mirrors ItemDetailView.svelte */
	.sk-detail {
		display: flex;
		flex-direction: column;
		gap: 14px;
		padding: 4px 0;
	}

	.sk-detail-body {
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding-top: 6px;
	}

	/* Generic rows & cards */
	.sk-row {
		display: flex;
		align-items: center;
		gap: 12px;
		min-height: 48px;
		padding: 10px 12px;
	}

	.sk-row-lines {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.sk-card-stack {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.sk-card-block {
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding: 16px;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
	}

	/* Columns canvas variant: mirrors TimelineCanvas */
	.sk-columns {
		display: flex;
		height: 100%;
		overflow: hidden;
		background: var(--bg-surface);
	}

	.sk-cols-rail {
		flex: 0 0 var(--tl-rail-w);
		display: flex;
		flex-direction: column;
		background: var(--bg-subtle);
	}

	.sk-cols-corner {
		height: var(--header-h);
		border-bottom: 1px solid var(--border-subtle);
	}

	.sk-cols-hours {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 56px;
		padding-top: 20px;
	}

	.sk-cols-grid {
		flex: 1;
		display: flex;
		min-width: 0;
		overflow: hidden;
	}

	.sk-col {
		flex: 0 0 204px;
		display: flex;
		flex-direction: column;
		border-left: 1px solid var(--border-subtle);
	}

	.sk-col-head {
		display: flex;
		align-items: center;
		gap: 8px;
		height: var(--header-h);
		padding: 0 14px;
		background: var(--bg-subtle);
		border-bottom: 1px solid var(--border-subtle);
	}

	.sk-col-body {
		flex: 1;
		padding: 10px 12px;
		background-image: repeating-linear-gradient(
			to bottom,
			transparent 0,
			transparent 67px,
			var(--border-subtle) 67px,
			var(--border-subtle) 68px
		);
	}

	.sk-col-card {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 10px 12px;
		border-radius: var(--radius-md);
		background: var(--bg-card);
	}

	@media (min-width: 640px) {
		.sk-feed {
			gap: 20px;
		}
		.sk-feed-card {
			padding: 20px 22px;
		}
		.sk-feed-meta {
			gap: 8px;
			margin-bottom: 12px;
		}
		.sk-feed-body {
			gap: 16px;
		}
		.sk-feed-art {
			width: 92px;
			height: 92px;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.sk-bar,
		.sk-dot {
			animation: none;
			background: var(--sk-base);
		}
		.sk-soft {
			background: var(--sk-soft-base);
		}
	}
</style>
