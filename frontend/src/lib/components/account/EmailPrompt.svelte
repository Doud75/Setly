<script lang="ts">
	import { onMount } from 'svelte';

	const STORAGE_KEY = 'email_prompt_hidden_until';
	const HIDDEN_FOR = 30 * 24 * 60 * 60 * 1000;

	// Affiché une fois l'appareil interrogé : le serveur ignore s'il est masqué.
	let visible = $state(false);

	onMount(() => {
		try {
			visible = !(Number(localStorage.getItem(STORAGE_KEY)) > Date.now());
		} catch {
			visible = true; // stockage refusé par le navigateur
		}
	});

	function hide() {
		visible = false;
		try {
			localStorage.setItem(STORAGE_KEY, String(Date.now() + HIDDEN_FOR));
		} catch {
			// Masqué jusqu'au prochain chargement de la page.
		}
	}
</script>

{#if visible}
	<aside
		aria-label="Adresse email"
		class="border-b border-indigo-200 bg-indigo-50 dark:border-indigo-900 dark:bg-indigo-950"
	>
		<div
			class="container mx-auto flex items-center justify-between gap-4 px-4 py-3 text-sm text-indigo-900 sm:px-6 dark:text-indigo-100"
		>
			<p>
				Ajoutez et confirmez votre adresse email : elle servira à récupérer votre compte si vous
				oubliez votre mot de passe.
				<a href="/settings/account#email" class="font-semibold underline">Mon Compte</a>
			</p>
			<button
				type="button"
				onclick={hide}
				class="shrink-0 rounded-md px-3 py-2 font-semibold hover:bg-indigo-100 dark:hover:bg-indigo-900"
			>
				Plus tard
			</button>
		</div>
	</aside>
{/if}
