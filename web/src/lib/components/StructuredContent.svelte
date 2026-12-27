<script lang="ts">
	import type { FieldDefinition } from '../api/types';
	import { formatScientificValue } from '../registry/formatting';
	import { partitionPayloadFields } from '../registry/stream';
	import {
		humanizeKey,
		INTERNAL_NOISE_KEYS,
		isBlockObject,
		isEmptyValue
	} from '../registry/structured';
	import Disclosure from './Disclosure.svelte';
	import Icon from './Icon.svelte';
	import StructuredValue from './StructuredValue.svelte';

	interface Props {
		payload: Record<string, unknown>;
		fields?: FieldDefinition[];
		unknownRendererHint?: string;
		omitKeys?: string[];
		showRawToggle?: boolean;
	}

	let {
		payload,
		fields = [],
		unknownRendererHint,
		omitKeys = [],
		showRawToggle = false
	}: Props = $props();

	let omitSet = $derived(new Set(omitKeys));

	interface RenderedProperty {
		key: string;
		label: string;
		value: unknown;
		isBlock: boolean;
		isNumeric: boolean;
		unit?: string;
		missingness?: string;
		enumValues?: string[];
		icon?: 'calendar' | 'zap';
	}

	let properties = $derived.by((): RenderedProperty[] => {
		const p = partitionPayloadFields(payload, fields);
		const list: RenderedProperty[] = [];

		for (const d of p.declared) {
			if (omitSet.has(d.field.path)) continue;
			const isNumeric = d.field.type === 'number' || d.field.type === 'integer';
			const showMissing = Boolean(d.value === null && d.field.missingness && isNumeric);
			if (isEmptyValue(d.value) && !showMissing) continue;

			const cleanUnit =
				d.field.unit && !d.field.unit.toLowerCase().includes('declared by')
					? d.field.unit
					: undefined;
			list.push({
				key: d.field.path,
				label: d.field.label,
				value: d.value,
				isBlock: isBlockObject(d.value),
				isNumeric,
				unit: cleanUnit,
				missingness: d.field.missingness,
				enumValues: d.field.enum
			});
		}

		for (const e of p.extra) {
			if (INTERNAL_NOISE_KEYS.has(e.key) || omitSet.has(e.key) || isEmptyValue(e.value)) continue;
			list.push({
				key: e.key,
				label: humanizeKey(e.key),
				value: e.value,
				isBlock: isBlockObject(e.value),
				isNumeric: false
			});
		}

		return list;
	});
</script>

{#if unknownRendererHint || properties.length > 0 || showRawToggle}
	<div class="structured">
		{#if unknownRendererHint}
			<div class="hint-note">
				<Icon name="code" size={12} />
				<code class="mono">{unknownRendererHint}</code>
			</div>
		{/if}

		{#if properties.length > 0}
			<dl class="prop-card">
				{#each properties as prop (prop.key)}
					<div class="prop-row" class:is-block={prop.isBlock}>
						<dt class="prop-key">
							{#if prop.icon}
								<span class="prop-icon" aria-hidden="true">
									<Icon name={prop.icon} size={13} />
								</span>
							{/if}
							<span>{prop.label}</span>
						</dt>
						<dd class="prop-val">
							{#if prop.isNumeric}
								{@const formatted = formatScientificValue(
									prop.value,
									prop.unit,
									typeof payload.quality === 'string' ? payload.quality : undefined
								)}
								{#if formatted.state === 'missing'}
									<span class="pill missing-pill" title={prop.missingness || 'Unavailable'}>
										No data
									</span>
								{:else if formatted.state === 'pending' || formatted.state === 'failed' || formatted.state === 'na'}
									<span
										class="pill"
										class:pill-warning={formatted.state === 'pending'}
										class:pill-danger={formatted.state === 'failed'}
										title={formatted.exactText}
									>
										{formatted.text}
									</span>
								{:else}
									<span
										class="metric-chip tabular"
										style="--metric-chip-bg: var(--surface-container-highest)"
										title={formatted.exactText}
									>
										<strong>{prop.value}</strong>
										{#if prop.unit}
											<span class="metric-unit">{prop.unit}</span>
										{/if}
									</span>
								{/if}
							{:else}
								<StructuredValue
									value={prop.value}
									keyHint={prop.key}
									enumValues={prop.enumValues}
									unit={prop.unit}
								/>
							{/if}
						</dd>
					</div>
				{/each}
			</dl>
		{/if}

		{#if showRawToggle}
			<Disclosure title="Raw data" padded>
				<pre class="raw-json mono">{JSON.stringify(payload, null, 2)}</pre>
			</Disclosure>
		{/if}
	</div>
{/if}

<style>
	.structured {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}
	.hint-note {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		align-self: flex-start;
		font-size: 12px;
		color: var(--text-muted);
		padding: 5px 12px;
		border-radius: var(--radius-pill);
		background: var(--surface-container);
	}
	.prop-card {
		margin: 0;
		display: flex;
		flex-direction: column;
		border-radius: var(--radius-lg);
		overflow: hidden;
		background: var(--surface-container);
	}
	.prop-row {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: 6px;
		padding: 14px 16px;
		border-bottom: 0;
		font-size: 13.5px;
		align-items: start;
	}
	@media (min-width: 400px) {
		.prop-row {
			grid-template-columns: minmax(96px, 132px) minmax(0, 1fr);
			gap: 12px;
			align-items: center;
		}
	}
	.prop-row:last-child {
		border-bottom: 0;
	}
	.prop-row.is-block {
		grid-template-columns: 1fr;
		gap: 10px;
		align-items: start;
		padding: 14px 16px;
	}
	.prop-key {
		color: var(--text-muted);
		display: inline-flex;
		align-items: center;
		gap: 6px;
		overflow-wrap: anywhere;
		font-size: 12px;
		font-weight: 600;
	}
	.prop-row.is-block .prop-key {
		color: var(--text-secondary);
	}
	.prop-icon {
		display: inline-flex;
		align-items: center;
		color: var(--text-faint);
		flex-shrink: 0;
	}
	.prop-val {
		margin: 0;
		color: var(--text-primary);
		overflow-wrap: anywhere;
		min-width: 0;
	}
	.missing-pill {
		border-style: dashed;
		color: var(--text-faint);
		font-style: italic;
	}
	.raw-json {
		width: 100%;
		margin: 0;
		padding: 14px 16px;
		border-radius: var(--radius-md);
		background: var(--bg-inset);
		font-size: 12px;
		line-height: 1.55;
		max-height: 240px;
		overflow: auto;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
</style>
