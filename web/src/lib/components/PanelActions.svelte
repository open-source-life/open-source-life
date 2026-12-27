<script module lang="ts">
	import { getContext, setContext, type Snippet } from 'svelte';

	const key = Symbol('panel-actions');

	export function providePanelActions() {
		const actions = $state<{ render?: Snippet }>({});
		return setContext(key, actions);
	}
</script>

<script lang="ts">
	let { children }: { children: Snippet } = $props();
	const actions = getContext<ReturnType<typeof providePanelActions> | undefined>(key);

	// One active detail or editor fills the space between Back and Close.
	$effect(() => {
		if (!actions) return;
		actions.render = children;
		return () => { actions.render = undefined; };
	});
</script>

{#if !actions}
	{@render children()}
{/if}
