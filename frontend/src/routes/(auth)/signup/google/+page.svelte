<script lang="ts">
	import { untrack } from 'svelte';
	import { enhance } from '$app/forms';
	import Button from '$lib/components/ui/Button.svelte';
	import Input from '$lib/components/ui/Input.svelte';
	import type { ActionData, PageData } from './$types';

	let { data, form }: { data: PageData; form: ActionData } = $props();

	let username = $state(untrack(() => form?.username ?? data.suggestedUsername));
	let isSubmitting = $state(false);
</script>

<div class="space-y-6">
	<div>
		<h2
			class="text-center text-2xl leading-9 font-bold tracking-tight text-slate-900 dark:text-white"
		>
			Choisissez votre nom d'utilisateur
		</h2>
		<p class="mt-2 text-center text-sm text-slate-600 dark:text-slate-400">
			C'est le nom que verront les membres de vos groupes.
		</p>
	</div>

	<form
		method="POST"
		class="space-y-6"
		use:enhance={({ cancel }) => {
			// Un second envoi échouerait, et sa réponse mènerait à la page de connexion.
			if (isSubmitting) return cancel();
			isSubmitting = true;
			return async ({ update }) => {
				await update();
				isSubmitting = false;
			};
		}}
	>
		<div class="space-y-1">
			<Input
				label="Nom d'utilisateur"
				id="username"
				name="username"
				maxlength={50}
				required
				bind:value={username}
			/>
			<p class="text-xs text-slate-500 dark:text-slate-400">
				3 à 50 caractères : lettres sans accent, chiffres et underscores.
			</p>
		</div>

		{#if form?.error}
			<p role="alert" class="text-sm font-medium text-red-500">{form.error}</p>
		{/if}

		<Button isLoading={isSubmitting}>Créer mon compte</Button>
	</form>
</div>
