<script lang="ts">
	let { value }: { value: number } = $props();
</script>

<div class="dz-progress" role="progressbar" aria-valuenow={value} aria-valuemin="0" aria-valuemax="100">
	<div class="dz-progress-fill" style:width="{value}%"></div>
</div>
