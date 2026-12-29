<script lang="ts">
	import { onMount } from 'svelte';

	let { letter }: { letter: string } = $props();
	let isApple = $state(false);

	onMount(() => {
		isApple = /^(Mac|iPhone|iPad|iPod)/.test(navigator.platform);
	});
</script>

<kbd
	class="inline-flex items-center whitespace-nowrap rounded border border-slate-300 bg-slate-100 px-1.5 py-0.5 font-mono text-xs font-semibold text-slate-800 shadow-sm dark:border-slate-600 dark:bg-slate-800 dark:text-slate-100"
>
	<span aria-hidden="true">{isApple ? '⌘' : 'Ctrl+'}{letter}</span>
	<span class="sr-only">{isApple ? 'Commande' : 'Contrôle'} {letter}</span>
</kbd>
