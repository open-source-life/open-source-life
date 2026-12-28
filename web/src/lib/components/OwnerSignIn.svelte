<script lang="ts">
	import { appStore } from '../state/store.svelte';

	let {
		onSignedIn,
		returnTo
	}: {
		onSignedIn?: () => void | Promise<void>;
		returnTo?: string;
	} = $props();

	let secret = $state('');
	let busy = $state(false);
	let error = $state('');

	function safeReturnTo(raw: string | null | undefined): string {
		const trimmed = (raw ?? '').trim();
		if (!trimmed || !trimmed.startsWith('/') || trimmed.startsWith('//') || /[\r\n]/.test(trimmed)) {
			return '';
		}
		return trimmed;
	}

	let resolvedReturnTo = $derived.by(() => {
		const explicit = safeReturnTo(returnTo);
		if (explicit) return explicit;
		if (typeof window === 'undefined') return '';
		return safeReturnTo(new URLSearchParams(window.location.search).get('return_to'));
	});

	let googleLoginHref = $derived(
		resolvedReturnTo ? `/auth/login?return_to=${encodeURIComponent(resolvedReturnTo)}` : '/auth/login'
	);

	async function handleSubmit(e: Event) {
		e.preventDefault();
		const value = secret.trim();
		if (!value || busy) return;
		busy = true;
		error = '';
		try {
			if (appStore.isLocalMode) {
				await appStore.api.establishLocalSession(value);
			} else {
				await appStore.api.loginWithKey(value);
			}
			secret = '';
			if (resolvedReturnTo && !onSignedIn) {
				window.location.assign(resolvedReturnTo);
				return;
			}
			await appStore.init();
			await onSignedIn?.();
		} catch (err) {
			error = appStore.describeError(err);
		} finally {
			busy = false;
		}
	}
</script>

<div class="owner-signin">
	{#if appStore.canGoogleAuth}
		<a class="btn btn-primary signin-google" href={googleLoginHref}>Sign in with Google</a>
	{/if}

	{#if appStore.canKeyAuth || appStore.isLocalMode}
		<form class="signin-form" onsubmit={handleSubmit}>
			<label class="signin-label" for="owner-secret-input">
				{appStore.isLocalMode ? 'Local capability' : 'Cluster key'}
			</label>
			<div class="signin-row">
				<input
					id="owner-secret-input"
					class="input mono"
					type="password"
					autocomplete="current-password"
					placeholder={appStore.isLocalMode ? 'Paste local capability' : 'osl_mesh_...'}
					bind:value={secret}
					required
				/>
				<button type="submit" class="btn btn-primary" disabled={busy || !secret.trim()}>
					{busy ? 'Signing in…' : appStore.isLocalMode ? 'Unlock' : 'Sign in'}
				</button>
			</div>
			{#if !appStore.isLocalMode}
				<p class="hint-text">From <code>private/cluster-key</code> or Settings.</p>
			{/if}
		</form>
	{:else if !appStore.canGoogleAuth}
		<p class="hint-text">Owner authentication is not configured on this node.</p>
	{/if}

	{#if error}
		<div class="notice-error" role="alert">{error}</div>
	{/if}
</div>

<style>
	.owner-signin {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}
	.signin-google {
		text-align: center;
		justify-content: center;
		text-decoration: none;
	}
	.signin-form {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.signin-label {
		font-size: 13px;
		font-weight: 500;
		color: var(--text-secondary);
	}
	.signin-row {
		display: flex;
		gap: 8px;
	}
	.signin-row .input {
		flex: 1;
		min-width: 0;
	}
	.mono {
		font-family: var(--font-mono, ui-monospace, SFMono-Regular, monospace);
		font-size: 12px;
	}
</style>
