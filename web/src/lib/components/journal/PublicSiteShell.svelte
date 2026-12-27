<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { SITE_NAME } from '$lib/journal/model';
	import { journalStore } from '$lib/journal/store.svelte';
	import { appStore } from '$lib/state/store.svelte';
	import Icon from '../Icon.svelte';
	import OwnerSignIn from '../OwnerSignIn.svelte';
	import ResearchView from '../ResearchView.svelte';

	let scrollEl: HTMLDivElement | undefined = $state();
	let signInOpen = $state(false);
	let avatarBroken = $state(false);

	let canSignIn = $derived(appStore.canGoogleAuth || appStore.canKeyAuth || appStore.isLocalMode);

	const DEFAULT_SITE_HOST = 'open-source-life.com';
	const DEFAULT_SITE_URL = 'https://open-source-life.com/';

	let siteHostname = $derived.by(() => {
		const raw = journalStore.parsed?.data.site;
		if (raw) {
			try {
				const host = new URL(raw).hostname;
				if (host) return host;
			} catch {}
		}
		if (typeof window !== 'undefined' && window.location.hostname) {
			return window.location.hostname;
		}
		return DEFAULT_SITE_HOST;
	});

	let isExternalDefaultSite = $derived.by(() => {
		if (siteHostname.toLowerCase() !== DEFAULT_SITE_HOST) return false;
		if (typeof window === 'undefined') return false;
		const currentHost = window.location.hostname.toLowerCase().replace(/^www\./, '');
		return currentHost !== DEFAULT_SITE_HOST;
	});

	onMount(() => {
		if (typeof window !== 'undefined') {
			const params = new URLSearchParams(window.location.search);
			if (params.has('signin') && canSignIn) {
				signInOpen = true;
			}
		}
		const onKey = (e: KeyboardEvent) => {
			if (e.key === 'Escape' && signInOpen) {
				e.preventDefault();
				signInOpen = false;
			}
		};
		const onOpenSignIn = () => {
			if (canSignIn) signInOpen = true;
		};
		window.addEventListener('keydown', onKey);
		window.addEventListener('osl:open-signin', onOpenSignIn);
		return () => {
			window.removeEventListener('keydown', onKey);
			window.removeEventListener('osl:open-signin', onOpenSignIn);
		};
	});

	function handleGoHome(event: MouseEvent) {
		if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
		event.preventDefault();
		if (journalStore.activeWeekId) {
			journalStore.navigateToWeek(null);
		} else {
			scrollEl?.scrollTo({ top: 0, behavior: 'smooth' });
		}
	}

	async function handleGoConcept(event: MouseEvent) {
		if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
		event.preventDefault();
		if (journalStore.activeWeekId) {
			journalStore.navigateToWeek(null);
			await tick();
			setTimeout(() => {
				const el = document.getElementById('concept');
				el?.scrollIntoView({ behavior: 'smooth', block: 'start' });
				el?.focus({ preventScroll: true });
			}, 60);
			return;
		}
		const el = document.getElementById('concept');
		el?.scrollIntoView({ behavior: 'smooth', block: 'start' });
		el?.focus({ preventScroll: true });
	}
</script>

<div class="public-scroll" bind:this={scrollEl}>
	<header class="public-header">
		<div class="public-masthead">
			<a
				class="identity"
				href={isExternalDefaultSite ? DEFAULT_SITE_URL : '/'}
				target={isExternalDefaultSite ? '_blank' : undefined}
				rel={isExternalDefaultSite ? 'noopener noreferrer' : undefined}
				onclick={isExternalDefaultSite ? undefined : handleGoHome}
			>
				{#if !avatarBroken}
					<img
						src="/icons/icon.svg"
						width="40"
						height="40"
						alt=""
						onerror={() => (avatarBroken = true)}
					/>
				{/if}
				<span>{siteHostname}</span>
			</a>

			<nav aria-label="Main">
				<a class="concept-link" href="/?concept" onclick={handleGoConcept}>
					<span>{SITE_NAME}</span>
					<Icon name="help" size={18} />
				</a>
			</nav>
		</div>
	</header>

	<main class="public-main">
		<ResearchView active={true} />
	</main>

	{#if signInOpen && canSignIn}
		<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
		<div class="signin-backdrop" onclick={(e) => { if (e.target === e.currentTarget) signInOpen = false; }}>
			<div class="surface-card signin-dialog" role="dialog" aria-modal="true" aria-labelledby="public-signin-title">
				<header class="signin-dialog-head">
					<h2 id="public-signin-title">Owner sign in</h2>
					<button type="button" class="btn btn-icon" aria-label="Close" onclick={() => (signInOpen = false)}>
						<Icon name="x" size={18} />
					</button>
				</header>
				<OwnerSignIn onSignedIn={() => { signInOpen = false; }} />
			</div>
		</div>
	{/if}
</div>

<style>
	.public-scroll {
		flex: 1;
		min-height: 0;
		width: 100%;
		overflow-y: auto;
		overflow-x: hidden;
		background: var(--bg-canvas);
		color: var(--text-primary);
		display: flex;
		flex-direction: column;
	}

	.public-header {
		padding-top: var(--safe-top);
		flex-shrink: 0;
	}

	.public-masthead {
		width: min(var(--paper-max-w, 1248px), 100%);
		margin: 0 auto;
		padding: 20px max(20px, var(--safe-right)) 12px max(20px, var(--safe-left));
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	@media (min-width: 640px) {
		.public-masthead {
			padding: 28px var(--paper-pad, 28px) 12px;
		}
	}

	.identity {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		min-height: 48px;
		padding: 4px 16px 4px 4px;
		border-radius: 24px;
		background: var(--bg-card);
		color: var(--text-primary);
		font-size: clamp(1rem, 0.9rem + 0.5vw, 1.375rem);
		font-weight: 630;
		letter-spacing: -0.025em;
		line-height: 1.25;
		text-decoration: none;
		transition: background var(--motion-effect-fast);
	}

	.identity:hover {
		background: var(--bg-card-hover);
	}

	.identity img {
		width: 40px;
		height: 40px;
		border-radius: 50%;
		object-fit: cover;
		flex-shrink: 0;
	}

	nav {
		margin-inline-start: auto;
	}

	.concept-link {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		min-height: 48px;
		padding: 8px 18px;
		border-radius: 24px;
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: clamp(0.875rem, 0.85rem + 0.2vw, 1.025rem);
		font-weight: 530;
		text-decoration: none;
		transition: background var(--motion-effect-fast);
	}

	.concept-link:hover {
		background: var(--tonal-bg-hover);
	}

	.public-main {
		flex: 1;
		min-width: 0;
		container-type: inline-size;
		container-name: journal;
	}

	.signin-backdrop {
		position: fixed;
		inset: 0;
		z-index: 80;
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 16px;
		background: var(--bg-scrim);
	}

	.signin-dialog {
		width: min(420px, 100%);
		display: flex;
		flex-direction: column;
		gap: 16px;
		background: var(--surface-container-high);
	}

	.signin-dialog-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.signin-dialog-head h2 {
		margin: 0;
		font-size: 18px;
		font-weight: 600;
	}
</style>
