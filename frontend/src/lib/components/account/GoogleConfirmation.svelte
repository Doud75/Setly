<script lang="ts">
	import { page } from '$app/state';
	import GoogleButton from '$lib/components/account/GoogleButton.svelte';
	import type { ConfirmedAction } from '$lib/confirmedAction';
	import { googleMessage } from '$lib/googleMessages';

	let {
		action,
		purpose,
		googleEnabled
	}: {
		action: ConfirmedAction;
		/** Complète « Avant de … ». */
		purpose: string;
		googleEnabled: boolean;
	} = $props();

	let failure = $derived(page.url.searchParams.get('action') === action ? googleMessage(page.url) : null);
</script>

<div class="mt-6 space-y-4 sm:max-w-xs">
	{#if googleEnabled}
		<p class="text-sm text-slate-700 dark:text-slate-200">
			Votre compte n'a pas de mot de passe. Avant {purpose}, confirmez que c'est bien vous avec le compte
			Google lié.
		</p>
		{#if failure}
			<p role="alert" class="text-sm text-red-500">{failure}</p>
		{/if}
		<GoogleButton label="Confirmer avec Google" mode="confirm" {action} />
	{:else}
		<p class="text-sm text-slate-700 dark:text-slate-200">
			Votre compte n'a pas de mot de passe. Il faut confirmer avec Google avant {purpose}, mais la
			connexion avec Google est désactivée sur ce site.
		</p>
	{/if}
</div>
