<script lang="ts">
	import { onMount } from 'svelte';
	import { enhance } from '$app/forms';
	import Button from '$lib/components/ui/Button.svelte';
	import Input from '$lib/components/ui/Input.svelte';
	import type { ActionData, PageData } from './$types';

	let { form, data }: { form: ActionData; data: PageData } = $props();

	// null : pas encore lu. Le serveur ne reçoit jamais le fragment de l'URL.
	let token = $state<string | null>(null);
	let isSubmitting = $state(false);
	// Résultat d'un lien précédent, ouvert dans le même onglet.
	let outdated = $state.raw<ActionData>(null);
	let result = $derived(form === outdated ? null : form);

	function readLink() {
		const fragment = location.hash.slice(1);
		if (!fragment) return false;
		token = fragment;
		// Le lien ne doit rester ni dans la barre d'adresse, ni dans l'historique.
		history.replaceState(history.state, '', location.pathname);
		return true;
	}

	onMount(() => {
		if (!readLink()) token = '';
	});
</script>

<!-- Un autre lien ouvert dans le même onglet ne recharge pas la page. -->
<svelte:window
	onhashchange={() => {
		if (readLink()) outdated = form;
	}}
/>

<svelte:head>
	<title>Choisir un nouveau mot de passe — Setly</title>
	<meta name="robots" content="noindex" />
	<meta name="referrer" content="no-referrer" />
</svelte:head>

<main class="flex min-h-screen items-center justify-center px-4 py-16">
	<div class="w-full max-w-md rounded-2xl bg-white p-8 shadow-xl dark:bg-slate-800">
		<h1 class="text-center text-xl font-bold text-slate-900 dark:text-white">
			Choisir un nouveau mot de passe
		</h1>

		{#if result?.error}
			<p role="alert" class="mt-4 text-sm font-medium text-red-600 dark:text-red-400">{result.error}</p>
		{/if}

		{#if token && !result?.final}
			<p class="mt-4 text-sm text-slate-600 dark:text-slate-300">
				Vos autres appareils seront déconnectés et vos tokens d'accès API révoqués. Au moins 8 caractères,
				dont une majuscule, un chiffre et un caractère spécial.
			</p>
			<form
				method="POST"
				class="mt-6 space-y-6"
				use:enhance={({ cancel }) => {
					// Un second envoi échouerait : le lien ne sert qu'une fois.
					if (isSubmitting) return cancel();
					isSubmitting = true;
					return async ({ update }) => {
						await update({ reset: false });
						isSubmitting = false;
					};
				}}
			>
				<input type="hidden" name="token" value={token} />
				<Input
					label="Nouveau mot de passe"
					id="new_password"
					name="new_password"
					type="password"
					autocomplete="new-password"
					required
					togglePasswordVisibility={true}
				/>
				<Input
					label="Confirmer le nouveau mot de passe"
					id="confirm_password"
					name="confirm_password"
					type="password"
					autocomplete="new-password"
					required
					togglePasswordVisibility={true}
				/>
				<Button isLoading={isSubmitting}>Changer mon mot de passe</Button>
			</form>
		{:else if token === '' || result?.final}
			<p class="mt-4 text-sm text-slate-600 dark:text-slate-300">
				{#if token === ''}Ouvrez de nouveau le lien reçu, ou demandez-en un autre.{:else}Demandez un nouveau
					lien.{/if}
			</p>
			{#if data.canRequestLink}
				<a
					href="/forgot-password"
					class="mt-6 inline-block text-sm font-semibold text-indigo-500 hover:text-indigo-400"
				>
					Demander un lien
				</a>
			{/if}
		{/if}
	</div>
</main>
