<script lang="ts">
	import { appStore } from '$lib/state/store.svelte';
	import Icon from '../Icon.svelte';

	interface Props {
		email?: string;
	}

	let { email = '' }: Props = $props();
	let trimmedEmail = $derived(email.trim());
	let showSignIn = $derived(
		appStore.isPublicVisitor && (appStore.canGoogleAuth || appStore.canKeyAuth || appStore.isLocalMode)
	);

	function requestSignIn() {
		if (typeof window !== 'undefined') {
			window.dispatchEvent(new CustomEvent('osl:open-signin'));
		}
	}
</script>

{#if trimmedEmail || showSignIn}
	<footer id="footer" class="site-footer" tabindex="-1">
		<div class="footer-left">
			{#if trimmedEmail}
				<a class="pill-btn tinted" href="mailto:{trimmedEmail}">
					<Icon name="mail" size={18} />
					<span>{trimmedEmail}</span>
				</a>
			{/if}
		</div>

		<div class="footer-right">
			{#if showSignIn}
				<button type="button" class="pill-btn subtle" onclick={requestSignIn}>
					<Icon name="lock" size={16} />
					<span>Owner sign in</span>
				</button>
			{/if}
		</div>
	</footer>
{/if}

<style>
	.site-footer {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		width: min(var(--paper-max-w), 100%);
		margin: 36px auto 0;
		padding: 28px 20px 48px;
		outline: none;
	}

	.footer-left,
	.footer-right {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 10px;
	}

	.pill-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		height: var(--btn-h-sm);
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 0.875rem;
		font-weight: 530;
		text-decoration: none;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.pill-btn:hover {
		background: var(--tonal-bg-hover);
	}

	.pill-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.pill-btn.subtle {
		background: var(--bg-card);
		color: var(--text-secondary);
	}

	.pill-btn.subtle:hover {
		background: var(--bg-card-hover);
		color: var(--text-primary);
	}

	@container journal (min-width: 600px) {
		.site-footer {
			padding: 32px clamp(24px, 4cqi, 48px) 56px;
		}
	}
</style>
