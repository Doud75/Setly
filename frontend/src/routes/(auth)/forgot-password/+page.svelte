<script lang="ts">
	import { enhance } from '$app/forms';
	import Button from '$lib/components/ui/Button.svelte';
	import Input from '$lib/components/ui/Input.svelte';
	import type { ActionData } from './$types';

	let { form }: { form: ActionData } = $props();

	let isSubmitting = $state(false);
</script>

<svelte:head>
	<title>Mot de passe oublié — Setly</title>
</svelte:head>

<div class="space-y-6">
	<h1 class="text-center text-2xl leading-9 font-bold tracking-tight text-slate-900 dark:text-white">
		Mot de passe oublié
	</h1>

	{#if form?.requested}
		<div role="status" class="space-y-3 text-sm text-slate-600 dark:text-slate-300">
			<p>
				Si ce compte existe et a une adresse email confirmée, un lien vient d'y être envoyé. Il est
				valable 1 heure.
			</p>
			<p>Rien reçu d'ici quelques minutes ? Vérifiez vos spams.</p>
		</div>
	{:else}
		<p class="text-sm text-slate-600 dark:text-slate-300">
			Nous enverrons un lien pour choisir un nouveau mot de passe à l'adresse email confirmée de votre
			compte.
		</p>
		<form
			method="POST"
			class="space-y-6"
			use:enhance={({ cancel }) => {
				if (isSubmitting) return cancel();
				isSubmitting = true;
				return async ({ update }) => {
					await update({ reset: false });
					isSubmitting = false;
				};
			}}
		>
			<Input
				label="Nom d'utilisateur ou adresse email"
				id="identifier"
				name="identifier"
				autocomplete="username"
				autocapitalize="none"
				maxlength={254}
				required
				value={form?.identifier ?? ''}
			/>
			{#if form?.error}
				<p role="alert" class="text-sm font-medium text-red-600 dark:text-red-400">{form.error}</p>
			{/if}
			<Button isLoading={isSubmitting}>Recevoir le lien</Button>
		</form>
	{/if}

	<p class="text-sm text-slate-500 dark:text-slate-400">
		Votre compte n'a pas d'adresse email ? Contactez la personne qui gère ce site : elle peut vous créer
		un lien.
	</p>
	<p class="text-center text-sm">
		<a href="/login" class="font-semibold text-indigo-500 hover:text-indigo-400">Retour à la connexion</a>
	</p>
</div>
