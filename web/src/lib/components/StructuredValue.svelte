<script lang="ts">
	import { formatDisplayDate, formatExactTimestamp } from '../registry/formatting';
	import {
		humanizeKey,
		isBlockObject,
		isCodeLike,
		isEmail,
		isEmptyValue,
		isFactList,
		isHandle,
		isHttpUrl,
		isIsoDate,
		isIsoDateTime,
		isPrimitiveArray,
		isTimezone,
		resolveSemanticBadge,
		shortUrl,
		truncateCode,
		visibleEntries,
		type SemanticTone
	} from '../registry/structured';
	import { appStore } from '../state/store.svelte';
	import CopyChip from './CopyChip.svelte';
	import Icon from './Icon.svelte';
	import StructuredValue from './StructuredValue.svelte';

	interface Props {
		value: unknown;
		depth?: number;
		keyHint?: string;
		enumValues?: string[];
		unit?: string;
	}

	let { value, depth = 0, keyHint, enumValues, unit }: Props = $props();

	function toneClass(tone: SemanticTone): string {
		return tone === 'neutral' ? '' : `pill-${tone}`;
	}

	function openLink(e: MouseEvent, url: string) {
		if (appStore.api.isDesktopApp()) {
			e.preventDefault();
			appStore.api.openExternal(url);
		}
	}
</script>

{#if isEmptyValue(value)}
	<!-- Omit null / empty values cleanly -->
{:else if typeof value === 'boolean'}
	<span class="pill" class:pill-success={value}>
		<Icon name={value ? 'check' : 'x'} size={11} />
		<span>{value ? 'Yes' : 'No'}</span>
	</span>
{:else if typeof value === 'number'}
	<span class="metric-chip tabular" style="--metric-chip-bg: var(--surface-container-high)">
		<strong>{value}</strong>
		{#if unit}
			<span class="metric-unit">{unit}</span>
		{/if}
	</span>
{:else if typeof value === 'string'}
	{@const trimmed = value.trim()}
	{#if isHttpUrl(trimmed)}
		<a
			href={trimmed}
			target="_blank"
			rel="noopener noreferrer"
			class="smart-link"
			title={trimmed}
			onclick={(e) => openLink(e, trimmed)}
		>
			<Icon name="external" size={11} />
			<span class="smart-link-text">{shortUrl(trimmed)}</span>
		</a>
	{:else if isEmail(trimmed)}
		<a href={`mailto:${trimmed}`} class="smart-link" title={trimmed}>
			<Icon name="mail" size={11} />
			<span class="smart-link-text">{trimmed}</span>
		</a>
	{:else if isIsoDateTime(trimmed)}
		<span class="smart-chip tabular" title={trimmed}>
			<Icon name="clock" size={11} />
			<span>{formatExactTimestamp(trimmed)}</span>
		</span>
	{:else if isIsoDate(trimmed)}
		<span class="smart-chip tabular" title={trimmed}>
			<Icon name="calendar" size={11} />
			<span>{formatDisplayDate(trimmed)}</span>
		</span>
	{:else if isTimezone(trimmed)}
		<span class="smart-chip" title={`Timezone: ${trimmed}`}>
			<Icon name="globe" size={11} />
			<span>{trimmed}</span>
		</span>
	{:else if isHandle(trimmed)}
		<span class="pill pill-accent">{trimmed}</span>
	{:else if isCodeLike(trimmed, keyHint)}
		<CopyChip
			text={trimmed}
			label={truncateCode(trimmed)}
			title={`Click to copy: ${trimmed}`}
			compact
		/>
	{:else}
		{@const badge = resolveSemanticBadge(trimmed, keyHint, enumValues)}
		{#if badge}
			<span class="pill {toneClass(badge.tone)}">
				{#if badge.icon}
					<Icon name={badge.icon} size={11} />
				{/if}
				<span>{badge.label}</span>
			</span>
		{:else}
			<span class="val-text">{value}</span>
		{/if}
	{/if}
{:else if isFactList(value)}
	<div class="nested-card">
		{#each value as fact}
			{#if !isEmptyValue(fact.value)}
				<div class="nested-row" class:is-block={isBlockObject(fact.value)}>
					<span class="nested-key">{fact.label}</span>
					<div class="nested-val">
						<StructuredValue value={fact.value} depth={depth + 1} keyHint={fact.label} />
					</div>
				</div>
			{/if}
		{/each}
	</div>
{:else if Array.isArray(value)}
	{@const nonEmpty = value.filter((item) => !isEmptyValue(item))}
	{#if isPrimitiveArray(nonEmpty)}
		<div class="chip-wrap">
			{#each nonEmpty as item}
				{#if typeof item === 'string'}
					{@const t = item.trim()}
					{#if isHttpUrl(t) || isEmail(t) || isIsoDate(t) || isIsoDateTime(t) || isCodeLike(t, keyHint)}
						<StructuredValue value={item} depth={depth + 1} {keyHint} />
					{:else}
						{@const badge = resolveSemanticBadge(t, keyHint)}
						<span class="pill {badge ? toneClass(badge.tone) : ''}">
							{#if badge?.icon}
								<Icon name={badge.icon} size={11} />
							{/if}
							<span>{badge ? badge.label : t}</span>
						</span>
					{/if}
				{:else if typeof item === 'boolean'}
					<StructuredValue value={item} depth={depth + 1} />
				{:else}
					<span class="pill tabular">{String(item)}</span>
				{/if}
			{/each}
		</div>
	{:else}
		<div class="obj-array">
			{#each nonEmpty as item}
				<div class="obj-array-item">
					<StructuredValue value={item} depth={depth + 1} />
				</div>
			{/each}
		</div>
	{/if}
{:else if typeof value === 'object' && value !== null}
	{@const entries = visibleEntries(value as Record<string, unknown>)}
	{#if entries.length > 0}
		<div class="nested-card" class:is-deep={depth > 0}>
			{#each entries as [k, v]}
				<div class="nested-row" class:is-block={isBlockObject(v)}>
					<span class="nested-key">{humanizeKey(k)}</span>
					<div class="nested-val">
						<StructuredValue value={v} depth={depth + 1} keyHint={k} />
					</div>
				</div>
			{/each}
		</div>
	{/if}
{/if}

<style>
	.val-text {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		color: var(--text-primary);
		line-height: 1.55;
	}
	.chip-wrap {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px;
	}
	.smart-chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		max-width: 100%;
		min-height: 26px;
		padding: 3px 10px;
		border-radius: var(--radius-pill);
		font-size: 12.5px;
		font-weight: 500;
		line-height: 18px;
		color: var(--text-secondary);
		background: var(--surface-container-high);
	}
	.chip-prefix {
		color: var(--text-faint);
		font-weight: 400;
	}
	.smart-link {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		max-width: 100%;
		min-height: 28px;
		padding: 3px 12px;
		border-radius: var(--radius-pill);
		font-size: 12.5px;
		font-weight: 500;
		color: var(--tone-accent-on-container);
		background: var(--tone-accent-bg);
		text-decoration: none;
		transition: background 120ms ease;
	}
	.smart-link:hover {
		background: var(--tone-accent-bg-hover);
		text-decoration: none;
	}
	.smart-link-text {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	/* Generic nested objects & arrays */
	.obj-array {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.obj-array-item {
		padding: 12px 14px;
		border-radius: var(--radius-md);
		background: var(--surface-container-high);
	}
	.nested-card {
		display: flex;
		flex-direction: column;
		border-radius: var(--radius-md);
		background: var(--surface-container-high);
		overflow: hidden;
	}
	.nested-card.is-deep {
		background: var(--surface-container-highest);
	}
	.nested-row {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: 4px;
		padding: 10px 14px;
		align-items: start;
	}
	@media (min-width: 420px) {
		.nested-row {
			grid-template-columns: minmax(88px, 128px) minmax(0, 1fr);
			gap: 8px 12px;
			align-items: center;
		}
	}
	.nested-row.is-block {
		grid-template-columns: 1fr;
		gap: 8px;
		align-items: start;
	}
	.nested-key {
		font-size: 12px;
		color: var(--text-muted);
		font-weight: 500;
		overflow-wrap: anywhere;
	}
	.nested-val {
		font-size: 13px;
		color: var(--text-primary);
		min-width: 0;
	}
</style>
