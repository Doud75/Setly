<script lang="ts">
	import { onMount } from 'svelte';

	let input: HTMLInputElement;
	onMount(() => input.focus());
</script>

<h2>Contenu</h2>
<button>Premier</button>
<input id="chosen" bind:this={input} />
