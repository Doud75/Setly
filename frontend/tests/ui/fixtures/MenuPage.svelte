<script lang="ts">
	import ActionDropdown from '$lib/components/ui/ActionDropdown.svelte';
	import DeleteSetlistForm from '$lib/components/setlist/DeleteSetlistForm.svelte';
	import { modalStore } from '$lib/stores/modalStore';
</script>

<a href="/">Accueil</a>
<ActionDropdown>
	{#snippet children({ close })}
		<button
			role="menuitem"
			onclick={() => {
				modalStore.open(DeleteSetlistForm, { setlistName: 'Été' });
				close();
			}}>Supprimer</button
		>
	{/snippet}
</ActionDropdown>
