<script lang="ts">
	import { onDestroy, untrack } from 'svelte';
	import { enhance } from '$app/forms';
	import Button from '$lib/components/ui/Button.svelte';
	import Input from '$lib/components/ui/Input.svelte';
	import type { Passkey } from '$lib/types';

	let { passkey, close }: { passkey: Passkey; close: () => void } = $props();

	let name = $state(untrack(() => passkey.name));
	let isSubmitting = $state(false);

	// Une réponse tardive ne doit pas fermer une autre modale, ouverte entre-temps.
	let isMounted = true;
	onDestroy(() => (isMounted = false));
</script>

<h3 class="text-lg font-semibold text-slate-900 dark:text-white">Renommer la passkey</h3>
<form
	method="POST"
	action="?/renamePasskey"
	class="mt-4 space-y-6"
	use:enhance={() => {
		isSubmitting = true;
		return async ({ update }) => {
			await update({ reset: false });
			isSubmitting = false;
			if (isMounted) close();
		};
	}}
>
	<input type="hidden" name="passkey_id" value={passkey.id} />
	<Input label="Nom" id="rename_passkey_name" name="name" maxlength={100} required bind:value={name} />
	<div class="flex justify-end gap-3">
		<Button type="button" variant="secondary" onclick={close} autoWidth>Annuler</Button>
		<Button isLoading={isSubmitting} autoWidth>Renommer</Button>
	</div>
</form>
