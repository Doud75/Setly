<script lang="ts">
	import { onDestroy } from 'svelte';
	import { enhance } from '$app/forms';
	import Button from '$lib/components/ui/Button.svelte';
	import Input from '$lib/components/ui/Input.svelte';
	import type { Passkey } from '$lib/types';

	let { passkey, hasPassword, close }: { passkey: Passkey; hasPassword: boolean; close: () => void } =
		$props();

	let isSubmitting = $state(false);

	// Une réponse tardive ne doit pas fermer une autre modale, ouverte entre-temps.
	let isMounted = true;
	onDestroy(() => (isMounted = false));
</script>

<h3 class="text-lg font-semibold text-slate-900 dark:text-white">Supprimer la passkey</h3>
<p class="mt-2 text-sm break-words text-slate-500 dark:text-slate-400">
	« <span class="font-bold">{passkey.name}</span> » ne permettra plus de se connecter à votre compte.
</p>
<form
	method="POST"
	action="?/deletePasskey"
	class="mt-4 space-y-6"
	use:enhance={() => {
		isSubmitting = true;
		return async ({ update }) => {
			await update();
			isSubmitting = false;
			if (isMounted) close();
		};
	}}
>
	<input type="hidden" name="passkey_id" value={passkey.id} />
	{#if hasPassword}
		<Input
			label="Mot de passe actuel"
			id="delete_passkey_current_password"
			name="current_password"
			type="password"
			autocomplete="current-password"
			required
			togglePasswordVisibility={true}
		/>
	{/if}
	<div class="flex justify-end gap-3">
		<Button type="button" variant="secondary" onclick={close} autoWidth>Annuler</Button>
		<button
			type="submit"
			disabled={isSubmitting}
			class="flex w-auto justify-center rounded-md bg-red-600 px-4 py-2.5 text-sm font-semibold text-white shadow-sm transition-colors hover:bg-red-500 disabled:cursor-not-allowed disabled:opacity-60"
		>
			{isSubmitting ? 'Suppression...' : 'Supprimer'}
		</button>
	</div>
</form>
