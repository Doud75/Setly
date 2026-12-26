<script lang="ts">
	import { onMount } from 'svelte';
	import { browserSupportsWebAuthn } from '@simplewebauthn/browser';
	import { goto } from '$app/navigation';
	import { isCancelled, loginErrorMessage, PasskeyLogin } from '$lib/passkey';

	let { redirectTo }: { redirectTo?: string } = $props();

	// Affiché une fois le navigateur interrogé : le serveur ignore ce qu'il sait faire.
	let supported = $state(false);
	let pending = $state(false);
	let notice = $state('');
	let error = $state('');

	const login = new PasskeyLogin({
		redirectTo: () => redirectTo,
		onVerifying: () => {
			pending = true;
			notice = error = '';
		},
		onSuccess: (target) => goto(target, { invalidateAll: true }),
		onFailure: (reason) => {
			pending = false;
			if (isCancelled(reason)) {
				notice = "Aucune passkey n'a été utilisée. Réessayez ou connectez-vous avec votre mot de passe.";
			} else {
				error = loginErrorMessage(reason);
			}
		}
	});

	onMount(() => {
		if (!browserSupportsWebAuthn()) return;
		supported = true;
		void login.suggest();
		return () => login.stop();
	});

	// Après un échec, les suggestions reviennent quand on retourne dans le champ.
	function suggestAgain(event: FocusEvent) {
		if (!supported || pending) return;
		if ((event.target as Element).matches?.('input[autocomplete$="webauthn"]')) void login.suggest();
	}

	async function start() {
		pending = true;
		notice = error = '';
		await login.start();
	}
</script>

<svelte:document onfocusin={suggestAgain} />

{#if supported}
	<div>
		<button
			type="button"
			onclick={start}
			disabled={pending}
			class="flex w-full items-center justify-center gap-3 rounded-md border border-slate-300 bg-white px-4 py-2.5 text-sm font-semibold text-slate-700 shadow-sm transition-colors hover:bg-slate-50 focus:ring-2 focus:ring-indigo-500 focus:ring-offset-2 focus:outline-none disabled:cursor-not-allowed disabled:opacity-60 dark:border-slate-600 dark:bg-slate-700 dark:text-slate-200 dark:hover:bg-slate-600 dark:focus:ring-offset-slate-800"
		>
			<svg
				class="h-5 w-5"
				viewBox="0 0 24 24"
				fill="none"
				stroke="currentColor"
				stroke-width="1.5"
				stroke-linecap="round"
				stroke-linejoin="round"
				aria-hidden="true"
			>
				<circle cx="8" cy="8" r="4.25" />
				<path d="M12.2 8.6 20.5 17v3.5H17v-2.25h-2.25V16H12.5l-1.6-1.6" />
			</svg>
			Se connecter avec une passkey
		</button>
		<p role="status" class="mt-2 text-center text-sm text-slate-600 empty:hidden dark:text-slate-300">
			{notice}
		</p>
		{#if error}
			<p role="alert" class="mt-2 text-center text-sm text-red-600 dark:text-red-400">{error}</p>
		{/if}
	</div>
{/if}
