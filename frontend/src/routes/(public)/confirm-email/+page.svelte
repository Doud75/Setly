<script lang="ts">
	import { onMount } from 'svelte';
	import { enhance } from '$app/forms';
	import Button from '$lib/components/ui/Button.svelte';
	import type { ActionData } from './$types';

	let { form }: { form: ActionData } = $props();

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
	<title>Confirmer mon adresse email — Setly</title>
	<meta name="robots" content="noindex" />
</svelte:head>

<main class="flex min-h-screen items-center justify-center px-4 py-16">
	<div class="w-full max-w-md rounded-2xl bg-white p-8 text-center shadow-xl dark:bg-slate-800">
		<h1 class="text-xl font-bold text-slate-900 dark:text-white">Confirmer mon adresse email</h1>

		{#if result?.confirmed}
			<p role="status" class="mt-4 text-sm text-slate-600 dark:text-slate-300">
				Votre adresse email est confirmée.
			</p>
		{:else}
			{#if result?.error}
				<p role="alert" class="mt-4 text-sm font-medium text-red-500">{result.error}</p>
			{/if}
			{#if result?.final}
				<p class="mt-2 text-sm text-slate-600 dark:text-slate-300">
					Vous pouvez faire une nouvelle demande depuis « Mon Compte ».
				</p>
			{:else if token}
				<p class="mt-4 text-sm text-slate-600 dark:text-slate-300">
					Confirmez seulement si le compte Setly cité dans l'email est le vôtre.
				</p>
				<form
					method="POST"
					class="mt-6"
					use:enhance={({ cancel }) => {
						// Un second envoi échouerait : le lien ne sert qu'une fois.
						if (isSubmitting) return cancel();
						isSubmitting = true;
						return async ({ update }) => {
							await update();
							isSubmitting = false;
						};
					}}
				>
					<input type="hidden" name="token" value={token} />
					<Button isLoading={isSubmitting}>Confirmer mon adresse</Button>
				</form>
			{:else if token === ''}
				<p class="mt-4 text-sm text-slate-600 dark:text-slate-300">
					Si vous venez de voir que votre adresse est confirmée, c'est terminé : vous pouvez fermer
					cette page. Sinon, ouvrez de nouveau le lien reçu par email.
				</p>
			{/if}
		{/if}

		<a
			href="/"
			class="mt-6 inline-block text-sm font-medium text-indigo-500 hover:text-indigo-400"
		>
			Aller sur Setly →
		</a>
	</div>
</main>
