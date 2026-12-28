<script lang="ts">
	import { untrack } from 'svelte';
	import { appStore } from '../state/store.svelte';
	import Disclosure from './Disclosure.svelte';
	import Icon from './Icon.svelte';
	import Select from './Select.svelte';
	import Skeleton from './Skeleton.svelte';
	import Switch from './Switch.svelte';

	const api = appStore.api;
	const intervals = [
		{ value: '60', label: 'Every minute' },
		{ value: '900', label: '15 minutes' },
		{ value: '1800', label: '30 minutes' },
		{ value: '3600', label: 'Hourly' }
	];
	let content = $derived(
		appStore.authoredStreams.map((stream) => ({ id: stream.id, label: stream.label }))
	);
	let open = $state(false);
	let deliveryOpen = $state(false);
	let mcpOpen = $state(false);
	let copied = $state<'token' | 'prompt' | 'http' | 'stdio' | ''>('');
	let sources = $state<Awaited<ReturnType<typeof api.getSources>>['items']>([]);
	let deliveries = $derived(sources.filter((source) => source.kind === 'agent'));
	let agents = $state<Awaited<ReturnType<typeof api.getAgents>>['items']>();
	let selected = $state<string[]>([]);
	let streams = $state<string[]>([]);
	let wikiWrite = $state(true);
	let wikiDelete = $state(false);
	let itemDelete = $state(false);
	let archiveRead = $state(false);
	let name = $state('');
	let token = $state('');
	let error = $state('');
	let busy = $state(false);

	let allSourcesSelected = $derived(sources.length > 0 && selected.length === sources.length);
	let allContentSelected = $derived(content.length > 0 && streams.length === content.length);

	let nodeOrigin = $derived(
		typeof window !== 'undefined' && window.location?.origin
			? window.location.origin
			: 'http://127.0.0.1:8080'
	);
	let mcpEndpoint = $derived(`${nodeOrigin}/mcp`);
	let mcpSetupPrompt = $derived(
		`Connect to my Open Source Life MCP server (${mcpEndpoint}), call get_setup_guide, and follow its instructions step by step to set up Open Source Life as my shared AI knowledge base in the Wiki folder.`
	);
	let mcpHttpConfig = $derived(
		JSON.stringify(
			{
				mcpServers: {
					'open-source-life': {
						url: mcpEndpoint,
						headers: {
							Authorization: `Bearer ${token || '<YOUR_AGENT_TOKEN>'}`
						}
					}
				}
			},
			null,
			2
		)
	);
	let mcpStdioConfig = $derived(
		JSON.stringify(
			{
				mcpServers: {
					'open-source-life': {
						command: 'open-source-life',
						args: ['mcp'],
						env: {
							OSL_AGENT_TOKEN: token || '<YOUR_AGENT_TOKEN>'
						}
					}
				}
			},
			null,
			2
		)
	);

	async function copySnippet(kind: 'token' | 'prompt' | 'http' | 'stdio', text: string) {
		try {
			await navigator.clipboard?.writeText(text);
			copied = kind;
			setTimeout(() => {
				if (copied === kind) copied = '';
			}, 2000);
		} catch {
			// Clipboard may be unavailable in restricted contexts.
		}
	}

	function formatAgentUsage(agent: { last_used_at?: string; tool_calls?: number }): string {
		const parts: string[] = [];
		if (agent.tool_calls && agent.tool_calls > 0) {
			parts.push(`${agent.tool_calls} ${agent.tool_calls === 1 ? 'call' : 'calls'}`);
		}
		if (agent.last_used_at) {
			const d = new Date(agent.last_used_at);
			if (!Number.isNaN(d.getTime())) {
				parts.push(`last used ${d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' })} ${d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })}`);
			}
		}
		return parts.join(' · ');
	}

	function toggleAllSources() {
		selected = allSourcesSelected ? [] : sources.map((s) => s.id);
	}

	function toggleAllContent() {
		streams = allContentSelected ? [] : content.map((c) => c.id);
	}

	// Reading grants and sources is only necessary when this panel is in use.
	let lastEpoch = appStore.vaultEpoch;
	$effect(() => {
		const epoch = appStore.vaultEpoch;
		if (epoch !== lastEpoch) {
			untrack(() => {
				lastEpoch = epoch;
				sources = [];
				agents = undefined;
				selected = [];
				streams = [];
				token = '';
				error = '';
			});
		}
		if (open) untrack(() => void refresh());
	});

	async function refresh(action?: () => Promise<unknown>) {
		if (busy) return;
		busy = true;
		error = '';
		try {
			if (action) await action();
			const [sourceList, agentList] = await Promise.all([api.getSources(), api.getAgents()]);
			sources = sourceList.items.filter((source) => source.kind !== 'external');
			selected = selected.filter((id) => sources.some((source) => source.id === id));
			agents = agentList.items;
		} catch (e) {
			error = appStore.describeError(e);
		} finally {
			busy = false;
		}
	}

	async function create() {
		const actions: string[] = [];
		if (selected.length) {
			actions.push('sources:read', 'sources:write', 'sources:configure');
		}
		if (streams.length) {
			actions.push('item.create', 'item.update', 'status.change');
			if (itemDelete) {
				actions.push('item.delete');
			}
		}
		if (wikiWrite) {
			actions.push('wiki:read', 'wiki:write');
		}
		if (wikiDelete) {
			if (!actions.includes('wiki:read')) actions.push('wiki:read');
			actions.push('wiki:delete');
		}
		if (archiveRead) {
			actions.push('archive:read');
		}
		if (!actions.length) {
			actions.push('wiki:read');
		}
		const key = await api.createAgent({ name, sources: selected, streams, actions });
		token = key.token;
		name = '';
	}
</script>

<Disclosure
	title="Agents"
	bind:open
	status={agents?.length ? `${agents.length} ${agents.length === 1 ? 'key' : 'keys'}` : ''}
>
	{#if open}
		{#if !agents && !error}
			<Skeleton variant="rows" count={3} label="Loading agents" />
		{:else}
			<div class="agent-settings" aria-busy={busy}>
				{#if error}
					<div class="notice-error notice-between" role="alert">
						<span>{error}</span>
						<button type="button" class="btn btn-sm" disabled={busy} onclick={() => refresh()}>Refresh</button>
					</div>
				{/if}

				{#if agents}
					{#if agents.length > 0}
						<div class="agent-list">
							{#each agents as agent (agent.id)}
								<div class="agent-card">
									<div class="agent-info">
										<span class="agent-name">{agent.name}</span>
										{#if agent.last_used_at || agent.tool_calls}
											<span class="agent-meta">{formatAgentUsage(agent)}</span>
										{/if}
									</div>
									<button
										type="button"
										class="btn btn-sm btn-subtle"
										aria-label={`Revoke ${agent.name}`}
										disabled={busy}
										onclick={() => refresh(() => api.revokeAgent(agent.id))}
									>
										Revoke
									</button>
								</div>
							{/each}
						</div>
					{/if}

					{#if token}
						<div class="token-card">
							<div class="section-head">
								<span class="section-title">Copy key now</span>
								<button
									type="button"
									class="btn btn-sm btn-primary"
									onclick={() => void copySnippet('token', token)}
								>
									{copied === 'token' ? 'Copied' : 'Copy key'}
								</button>
							</div>
							<textarea class="textarea mono" readonly value={token} rows="3"></textarea>
							<div>
								<button type="button" class="btn btn-sm btn-subtle" onclick={() => (token = '')}>
									Done
								</button>
							</div>
						</div>
					{:else}
						<form class="agent-form" onsubmit={(e) => { e.preventDefault(); void refresh(create); }}>
							<label class="field-label">
								<span>Name</span>
								<input
									class="input"
									bind:value={name}
									placeholder="Agent name"
									maxlength="100"
									required
								/>
							</label>

							<div class="scope-section">
								<div class="section-head">
									<span class="section-title">
										Sources
										{#if sources.length > 0}
											<span class="count-badge tabular">{selected.length}/{sources.length}</span>
										{/if}
									</span>
									{#if sources.length > 0}
										<button
											type="button"
											class="text-pill"
											onclick={toggleAllSources}
										>
											{allSourcesSelected ? 'Clear' : 'Select all'}
										</button>
									{/if}
								</div>
								{#if sources.length > 0}
									<div class="chip-grid" role="group" aria-label="Sources">
										{#each sources as source (source.id)}
											{@const checked = selected.includes(source.id)}
											<label class="scope-chip" class:is-selected={checked}>
												<input
													class="sr-only"
													type="checkbox"
													value={source.id}
													bind:group={selected}
												/>
												{#if checked}
													<Icon name="check" size={14} />
												{/if}
												<span>{source.name}</span>
											</label>
										{/each}
									</div>
								{:else}
									<p class="hint-text">No sources configured.</p>
								{/if}
							</div>

							{#if content.length > 0}
								<div class="scope-section">
									<div class="section-head">
										<span class="section-title">
											Content edits
											<span class="count-badge tabular">{streams.length}/{content.length}</span>
										</span>
										<button
											type="button"
											class="text-pill"
											onclick={toggleAllContent}
										>
											{allContentSelected ? 'Clear' : 'Select all'}
										</button>
									</div>
									<div class="chip-grid" role="group" aria-label="Content edits">
										{#each content as item (item.id)}
											{@const checked = streams.includes(item.id)}
											<label class="scope-chip" class:is-selected={checked}>
												<input
													class="sr-only"
													type="checkbox"
													value={item.id}
													bind:group={streams}
												/>
												{#if checked}
													<Icon name="check" size={14} />
												{/if}
												<span>{item.label}</span>
											</label>
										{/each}
									</div>
								</div>
							{/if}

							<div class="switch-group">
								<Switch
									bind:checked={wikiWrite}
									label="Wiki knowledge base"
									description="Read and edit Memories, Documents, Skills"
									class="choice-switch"
								/>
								<Switch
									bind:checked={wikiDelete}
									label="Allow deleting Wiki files"
									description="Requires confirmation"
									class="choice-switch"
								/>
								{#if streams.length > 0}
									<Switch
										bind:checked={itemDelete}
										label="Allow deleting stream items"
										description="Soft-delete time entries or hypotheses with confirmation"
										class="choice-switch"
									/>
								{/if}
								<Switch
									bind:checked={archiveRead}
									label="Read external collector archives"
									description="Imported emails, chats, web clips (untrusted input)"
									class="choice-switch"
								/>
							</div>

							<button
								type="submit"
								class="btn btn-primary"
								disabled={busy || (!selected.length && !streams.length && !wikiWrite && !wikiDelete && !archiveRead)}
							>
								Create key
							</button>
						</form>
					{/if}

					{#if deliveries.length}
						<Disclosure title="Expected delivery" variant="inline" bind:open={deliveryOpen}>
							{#if deliveryOpen}
								{#each deliveries as source (source.id)}
									<div class="agent-row">
										<span>{source.name}</span>
										<Select
											label={`${source.name} expected delivery`}
											value={String(source.interval)}
											options={intervals}
											disabled={busy}
											onchange={(value) => refresh(() => api.configureSource(source.id, { interval: Number(value) }))}
										/>
									</div>
								{/each}
							{/if}
						</Disclosure>
					{/if}

					<Disclosure title="MCP setup" variant="inline" status="/mcp" bind:open={mcpOpen}>
						{#if mcpOpen}
							<p class="hint-text">
								Connect any MCP client to <code>{mcpEndpoint}</code> via OAuth or Bearer token.
							</p>
							<div class="mcp-block">
								<div class="agent-row">
									<span class="mcp-label">Agent setup prompt</span>
									<button class="btn btn-sm" type="button" onclick={() => copySnippet('prompt', mcpSetupPrompt)}>
										{copied === 'prompt' ? 'Copied' : 'Copy'}
									</button>
								</div>
								<pre class="mcp-code"><code>{mcpSetupPrompt}</code></pre>
								<a href="/prompts/setup" target="_blank" rel="noreferrer">View full MCP setup guide (/prompts/setup)</a>
							</div>
							<div class="mcp-block">
								<div class="agent-row">
									<span class="mcp-label">Streamable HTTP</span>
									<button class="btn btn-sm" type="button" onclick={() => copySnippet('http', mcpHttpConfig)}>
										{copied === 'http' ? 'Copied' : 'Copy'}
									</button>
								</div>
								<pre class="mcp-code"><code>{mcpHttpConfig}</code></pre>
							</div>
							<div class="mcp-block">
								<div class="agent-row">
									<span class="mcp-label">Local stdio</span>
									<button class="btn btn-sm" type="button" onclick={() => copySnippet('stdio', mcpStdioConfig)}>
										{copied === 'stdio' ? 'Copied' : 'Copy'}
									</button>
								</div>
								<pre class="mcp-code"><code>{mcpStdioConfig}</code></pre>
							</div>
						{/if}
					</Disclosure>
					<a href="/openapi.json" target="_blank" rel="noreferrer">API contract</a>
				{/if}
			</div>
		{/if}
	{/if}
</Disclosure>

<style>
	.agent-settings {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: 16px;
		padding: 16px 18px;
		font-size: 13px;
		overflow-wrap: anywhere;
	}
	.agent-list {
		display: grid;
		gap: 6px;
	}
	.agent-card {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 10px 14px;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
	}
	.agent-info {
		display: grid;
		gap: 2px;
		min-width: 0;
	}
	.agent-name {
		font-weight: 560;
		color: var(--text-primary);
	}
	.agent-meta {
		font-size: 11px;
		color: var(--text-secondary);
	}
	.token-card {
		display: grid;
		gap: 10px;
		padding: 14px;
		border-radius: var(--radius-lg);
		background: var(--tonal-bg);
	}
	.agent-form {
		display: grid;
		gap: 16px;
	}
	.field-label {
		display: grid;
		gap: 6px;
		font-weight: 540;
		color: var(--text-secondary);
	}
	.scope-section {
		display: grid;
		gap: 8px;
	}
	.section-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}
	.section-title {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-weight: 560;
		color: var(--text-primary);
	}
	.count-badge {
		padding: 1px 7px;
		border-radius: var(--radius-pill);
		background: var(--bg-subtle);
		color: var(--text-secondary);
		font-size: 11px;
		font-weight: 600;
	}
	.text-pill {
		padding: 4px 10px;
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--osl-primary, var(--accent));
		font-size: 12px;
		font-weight: 580;
		cursor: pointer;
		transition: background var(--motion-effect-fast);
	}
	.text-pill:hover {
		background: var(--state-hover);
	}
	.chip-grid {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}
	.scope-chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: var(--btn-h-sm);
		padding: 6px 16px;
		border-radius: var(--radius-pill);
		border: 1px solid var(--border-subtle);
		background: var(--bg-card);
		color: var(--text-primary);
		font-size: 13px;
		font-weight: 520;
		cursor: pointer;
		user-select: none;
		transition:
			background var(--motion-effect-fast),
			border-color var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}
	.scope-chip:hover {
		background: var(--bg-card-hover);
	}
	.scope-chip.is-selected {
		border-color: transparent;
		border-radius: var(--radius-btn-selected-sm);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-weight: 560;
	}
	.scope-chip:has(:focus-visible) {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: 2px;
	}
	.switch-group {
		display: grid;
		gap: 4px;
	}
	.agent-settings :global(.choice-switch) {
		padding: 8px 12px;
		border-radius: var(--radius-md);
	}
	.agent-settings :global(.choice-switch:hover) {
		background: var(--bg-card-hover);
	}
	.agent-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		min-height: 44px;
	}
	.agent-row :global(.select-shell) {
		flex: 0 0 164px;
	}
	a {
		color: var(--link-color);
	}
	.mcp-block {
		display: grid;
		gap: 6px;
	}
	.mcp-label {
		font-weight: 500;
		color: var(--text-secondary);
	}
	.mcp-code {
		margin: 0;
		padding: 10px 12px;
		border-radius: var(--radius-sm);
		background: var(--bg-inset);
		border: 1px solid var(--border-subtle);
		font-family: var(--font-mono);
		font-size: 11px;
		line-height: 1.45;
		overflow-x: auto;
		white-space: pre;
	}
</style>
