<script lang="ts">
	let { name, retry }: { name: string; retry: () => void } = $props();
</script>

<div class="empty-state" role="alert">
	<span>Couldn’t load {name}.</span>
	<button type="button" class="btn btn-subtle" onclick={retry}>Retry</button>
</div>

<style>
	.empty-state { width: 100%; align-self: flex-start; }
</style>
