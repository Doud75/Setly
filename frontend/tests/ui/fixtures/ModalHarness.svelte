<script lang="ts">
	import type { Snippet } from 'svelte';
	import Modal from '$lib/components/ui/Modal.svelte';

	let { children, canClose = () => true }: { children: Snippet; canClose?: () => boolean } =
		$props();

	let isOpen = $state(false);
</script>

<button id="trigger" onclick={() => (isOpen = true)}>Ouvrir</button>
<Modal {isOpen} onClose={() => canClose() && (isOpen = false)}>{@render children()}</Modal>
