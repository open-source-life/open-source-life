<script lang="ts">
	import { SITE_NAME } from '$lib/journal/model';
	import Icon from '../Icon.svelte';

	const SITE_URL = 'https://open-source-life.com/';
</script>

<section id="concept" class="concept-section" tabindex="-1" aria-labelledby="concept-heading">
	<a
		class="concept-card"
		href={SITE_URL}
		target="_blank"
		rel="noopener noreferrer"
	>
		<div class="concept-copy">
			<h2 id="concept-heading">{SITE_NAME}</h2>
			<p>Treat routines like open-source code: test one change each week and publish your methods and results.</p>
			<span class="concept-link">
				<span>open-source-life.com</span>
				<Icon name="external" size={16} />
			</span>
		</div>

		<figure class="model" aria-label="Three layers of {SITE_NAME}">
			<svg class="pyramid" viewBox="0 0 328 310" aria-hidden="true">
				<g stroke="currentColor" stroke-width="1.6" stroke-linejoin="round">
					<path class="pyr-top" d="M142 25A260 260 0 0 1 192.5 63A63.2 63.2 0 0 1 91.5 63A260 260 0 0 1 142 25Z" />
					<path
						class="pyr-front"
						d="M67.6 89.4A98.4 98.4 0 0 0 216.4 89.4A260 260 0 0 1 249.9 145.3A161.6 161.6 0 0 1 34.1 145.3A260 260 0 0 1 67.6 89.4Z"
					/>
					<path
						class="pyr-side"
						d="M21.5 180.5A196.8 196.8 0 0 0 262.5 180.5A260 260 0 0 1 272 250.2A260 260 0 0 1 12 250.2A260 260 0 0 1 21.5 180.5Z"
					/>
				</g>
				<g class="pyr-guides" fill="currentColor">
					<path
						d="M160 62H326M190 155H326M216 248H326"
						stroke="currentColor"
						stroke-width="1.2"
						stroke-dasharray="3 4"
					/>
					<circle cx="160" cy="62" r="3.8" />
					<circle cx="190" cy="155" r="3.8" />
					<circle cx="216" cy="248" r="3.8" />
				</g>
			</svg>
			<figcaption>
				<span><strong>Open</strong>Public data</span>
				<span><strong>Source</strong>Experiments</span>
				<span><strong>Life</strong>Purpose &amp; integrity</span>
			</figcaption>
		</figure>
	</a>
</section>

<style>
	.concept-section {
		outline: none;
		container-type: inline-size;
	}

	.concept-card {
		--card-surface: var(--bg-card);
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		align-items: center;
		gap: clamp(24px, 4cqi, 48px);
		padding: clamp(24px, 4.5cqi, 48px);
		border-radius: var(--radius-xl);
		background: var(--card-surface);
		color: var(--text-primary);
		text-decoration: none;
		cursor: pointer;
		transition:
			background-color var(--motion-effect-fast),
			transform var(--motion-shape);
	}

	@container (min-width: 660px) {
		.concept-card {
			grid-template-columns: minmax(0, 1.08fr) minmax(0, 0.92fr);
		}
	}

	.concept-card:hover {
		--card-surface: var(--bg-card-hover);
	}

	.concept-card:active {
		--card-surface: var(--bg-card-active);
		transform: scale(0.992);
	}

	.concept-card:focus-visible {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-offset);
	}

	@media (prefers-reduced-motion: reduce) {
		.concept-card {
			transition: none;
		}
		.concept-card:active {
			transform: none;
		}
	}

	.concept-copy {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 14px;
		min-width: 0;
	}

	h2 {
		margin: 0;
		font-size: clamp(1.5rem, 1.2rem + 1.4cqi, 2.125rem);
		font-weight: 650;
		line-height: 1.15;
		letter-spacing: -0.028em;
		color: var(--text-primary);
	}

	.concept-copy p {
		margin: 0;
		max-width: 48ch;
		font-size: clamp(0.9875rem, 0.94rem + 0.25cqi, 1.125rem);
		line-height: 1.58;
		letter-spacing: -0.008em;
		color: var(--text-secondary);
		text-wrap: pretty;
	}

	.concept-link {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		margin-top: 4px;
		min-height: 36px;
		padding: 6px 14px;
		border-radius: var(--radius-pill);
		background: var(--osl-tint, var(--tone-accent-surface));
		color: var(--osl-on-tint, var(--tone-accent-on-container));
		font-size: 0.9375rem;
		font-weight: 580;
		white-space: nowrap;
		transition: background-color var(--motion-effect-fast);
	}

	.concept-card:hover .concept-link {
		background: var(--tone-accent-bg-hover);
	}

	.model {
		display: grid;
		grid-template-columns: minmax(96px, 1fr) max-content;
		align-items: center;
		gap: 16px;
		width: 100%;
		max-width: 460px;
		min-width: 0;
		margin: 0 auto;
		container-type: inline-size;
	}

	@container (max-width: 260px) {
		.model {
			grid-template-columns: minmax(0, 1fr);
		}
	}

	.pyramid {
		display: block;
		width: 100%;
		overflow: visible;
		color: var(--osl-primary, var(--tone-accent));
	}

	.pyr-top {
		fill: color-mix(in srgb, currentColor 5%, var(--card-surface));
	}

	.pyr-front {
		fill: color-mix(in srgb, currentColor 14%, var(--card-surface));
	}

	.pyr-side {
		fill: color-mix(in srgb, currentColor 28%, var(--card-surface));
	}

	.pyr-guides circle {
		stroke: var(--card-surface);
		stroke-width: 1.5;
	}

	.model figcaption {
		display: grid;
		grid-template-rows: repeat(3, 1fr);
		padding-block: 5%;
		align-items: center;
		line-height: 1.25;
		row-gap: 6px;
		height: 100%;
		color: var(--text-secondary);
		font-size: clamp(0.8125rem, 3.6cqi, 1.0625rem);
	}

	.model strong {
		display: block;
		color: var(--text-primary);
		letter-spacing: -0.02em;
		font-size: 1.32em;
		font-weight: 630;
	}
</style>
