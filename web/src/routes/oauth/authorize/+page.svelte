<script lang="ts">
	import { onMount } from 'svelte';
	import { appStore } from '$lib/state/store.svelte';
	import Icon from '$lib/components/Icon.svelte';
	import OwnerSignIn from '$lib/components/OwnerSignIn.svelte';
	import Skeleton from '$lib/components/Skeleton.svelte';
	import Switch from '$lib/components/Switch.svelte';

	interface OAuthPermissionOption {
		field: 'perm' | 'stream';
		value: string;
		label: string;
		description: string;
		checked: boolean;
		locked?: boolean;
	}

	interface OAuthConsentPayload {
		authenticated: boolean;
		client_id: string;
		client_name: string;
		redirect_uri: string;
		redirect_host: string;
		code_challenge: string;
		state: string;
		scope: string;
		return_to?: string;
		sign_in_url?: string;
		csrf_token?: string;
		permissions?: OAuthPermissionOption[];
	}

	function readInjectedConsent(): OAuthConsentPayload | null {
		if (typeof document === 'undefined') return null;
		const el = document.getElementById('osl-oauth-consent');
		if (!el?.textContent) return null;
		try {
			return JSON.parse(el.textContent) as OAuthConsentPayload;
		} catch {
			return null;
		}
	}

	const initial = readInjectedConsent();
	let consent = $state<OAuthConsentPayload | null>(initial);
	let permissions = $state<OAuthPermissionOption[]>(
		initial?.permissions?.map((item) => ({ ...item })) ?? []
	);
	let loading = $state(!initial);
	let loadError = $state('');

	onMount(() => {
		if (!consent) {
			void (async () => {
				try {
					const res = await fetch(window.location.href, {
						headers: { Accept: 'application/json' },
						credentials: 'same-origin'
					});
					if (!res.ok) {
						throw new Error(`Authorization request could not be loaded (${res.status}).`);
					}
					const next = (await res.json()) as OAuthConsentPayload;
					consent = next;
					permissions = next.permissions?.map((item) => ({ ...item })) ?? [];
					if (!next.authenticated) {
						void appStore.init();
					}
				} catch (err) {
					loadError = err instanceof Error ? err.message : 'Authorization request is unavailable.';
				} finally {
					loading = false;
				}
			})();
			return;
		}
		if (!consent.authenticated) {
			void appStore.init();
		}
	});
</script>

<main class="gate-shell">
	{#if loading}
		<section class="surface-card gate-card" aria-busy="true">
			<Skeleton variant="rows" count={3} label="Loading authorization request" />
		</section>
	{:else if loadError || !consent}
		<section class="surface-card gate-card">
			<div class="gate-head">
				<span class="gate-icon" aria-hidden="true">
					<Icon name="alert" size={22} />
				</span>
				<div>
					<h1>Authorization unavailable</h1>
					<p class="hint-text">Open this link from your MCP client to start a new connection.</p>
				</div>
			</div>
			{#if loadError}
				<div class="notice-error" role="alert">{loadError}</div>
			{/if}
			<a class="btn btn-subtle" href="/">Return to Open Source Life</a>
		</section>
	{:else if !consent.authenticated}
		<section class="surface-card gate-card">
			<div class="gate-head">
				<span class="gate-icon" aria-hidden="true">
					<Icon name="lock" size={22} />
				</span>
				<div>
					<h1>Sign in required</h1>
					<p class="hint-text">
						Sign in as the owner of this Open Source Life node before authorizing
						<strong>{consent.client_name}</strong>.
					</p>
				</div>
			</div>

			{#if appStore.bootstrapError}
				<div class="notice-error" role="alert">{appStore.bootstrapError}</div>
				{#if consent.sign_in_url}
					<a class="btn btn-primary" href={consent.sign_in_url}>Sign in to Open Source Life</a>
				{/if}
			{:else if !appStore.ready}
				<Skeleton variant="rows" count={2} label="Loading sign in options" />
			{:else}
				<OwnerSignIn returnTo={consent.return_to} onSignedIn={() => window.location.reload()} />
			{/if}
		</section>
	{:else}
		<section class="surface-card gate-card oauth-card">
			<div class="gate-head">
				<span class="gate-icon" aria-hidden="true">
					<Icon name="link" size={22} />
				</span>
				<div class="oauth-title-copy">
					<h1>Connect to Open Source Life</h1>
					<p class="hint-text">
						<strong>{consent.client_name}</strong> wants to connect to your Open Source Life MCP
						knowledge base.
					</p>
					{#if consent.redirect_host}
						<span class="pill mono oauth-host">Redirecting to {consent.redirect_host}</span>
					{/if}
				</div>
			</div>

			<form class="oauth-form" method="POST" action="/oauth/authorize">
				<input type="hidden" name="csrf_token" value={consent.csrf_token ?? ''} />
				<input type="hidden" name="client_id" value={consent.client_id} />
				<input type="hidden" name="redirect_uri" value={consent.redirect_uri} />
				<input type="hidden" name="code_challenge" value={consent.code_challenge} />
				<input type="hidden" name="state" value={consent.state} />
				<input type="hidden" name="scope" value={consent.scope} />

				<div class="m3-group-list" role="group" aria-label="Permissions">
					{#each permissions as perm (`${perm.field}:${perm.value}`)}
						<div class="m3-group-item m3-group-switch">
							<Switch
								name={perm.field}
								value={perm.value}
								bind:checked={perm.checked}
								disabled={Boolean(perm.locked)}
								label={perm.label}
								description={perm.description}
							/>
						</div>
					{/each}
				</div>

				<div class="oauth-actions">
					<button class="btn btn-primary" type="submit" name="decision" value="approve">
						Approve
					</button>
					<button class="btn btn-subtle" type="submit" name="decision" value="deny">
						Deny
					</button>
				</div>
			</form>

			<p class="hint-text">You can revoke this connection anytime in Settings → Agents.</p>
		</section>
	{/if}
</main>

<style>
	.oauth-card {
		max-width: 520px;
	}

	.oauth-title-copy {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 8px;
		min-width: 0;
	}

	.oauth-host {
		max-width: 100%;
	}

	.oauth-form {
		display: flex;
		flex-direction: column;
		gap: 20px;
	}

	.oauth-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 10px;
	}
</style>
