<script lang="ts">
	import { enhance } from '$app/forms';
	import Input from '$lib/components/ui/Input.svelte';
	import GoogleConfirmation from './GoogleConfirmation.svelte';
	import Button from '$lib/components/ui/Button.svelte';
	import type { EmailStatus } from '$lib/types';

	let {
		status,
		hasPassword,
		googleEnabled,
		isConfirmed,
		message,
		error
	}: {
		status: EmailStatus | null;
		hasPassword: boolean;
		googleEnabled: boolean;
		/** Compte sans mot de passe qui vient de confirmer avec Google. */
		isConfirmed: boolean;
		message?: string;
		error?: string;
	} = $props();

	let pendingAction = $state<string | null>(null);

	function submitting({ action }: { action: URL }) {
		pendingAction = action.search;
		return async ({ update }: { update: () => Promise<void> }) => {
			await update();
			pendingAction = null;
		};
	}
</script>

{#snippet passwordField(id: string)}
	{#if hasPassword}
		<Input
			label="Mot de passe actuel"
			{id}
			name="current_password"
			type="password"
			autocomplete="current-password"
			required
			togglePasswordVisibility={true}
		/>
	{/if}
{/snippet}

<section id="email" class="mx-auto mt-8 max-w-3xl rounded-xl bg-white p-6 shadow-lg dark:bg-slate-800">
	<h2 class="text-xl font-semibold text-slate-800 dark:text-slate-100">Adresse email</h2>
	<p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
		Facultative et visible par vous seul. Elle servira à récupérer votre compte si vous oubliez votre
		mot de passe.
	</p>

	<p role="status" class="mt-4 text-sm text-slate-700 empty:hidden dark:text-slate-200">
		{message ?? ''}
	</p>
	{#if error}
		<p role="alert" class="mt-4 text-sm text-red-500">{error}</p>
	{/if}

	{#if !status}
		<p role="alert" class="mt-4 text-sm text-red-500">
			Impossible de charger votre adresse email. Rechargez la page pour réessayer.
		</p>
	{:else}
		{#if status.email}
			<p class="mt-4 text-sm break-all text-slate-700 dark:text-slate-200">
				<strong>{status.email}</strong> — confirmée
			</p>
		{/if}
		{#if status.pending_email}
			<div class="mt-4 rounded-md bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">
				<p class="break-words">
					<strong class="break-all">{status.pending_email}</strong> — en attente de confirmation. Ouvrez le
					lien reçu à cette adresse, valable 24 heures. Pensez à vérifier vos spams.
					{#if status.email}
						D'ici là, votre adresse actuelle reste active.
					{/if}
				</p>
				<form method="POST" action="?/resendEmail" class="mt-3" use:enhance={submitting}>
					<Button
						variant="secondary"
						isLoading={pendingAction === '?/resendEmail'}
						disabled={pendingAction !== null}
						autoWidth>Renvoyer l'email</Button
					>
				</form>
			</div>
		{/if}

		{#if hasPassword || isConfirmed}
			<form method="POST" action="?/saveEmail" class="mt-6 space-y-4 sm:max-w-xs" use:enhance={submitting}>
				<Input
					label={status.email || status.pending_email ? 'Nouvelle adresse email' : 'Votre adresse email'}
					id="email_address"
					name="email"
					type="email"
					autocomplete="email"
					maxlength={254}
					required
				/>
				{@render passwordField('email_current_password')}
				<Button
					isLoading={pendingAction === '?/saveEmail'}
					disabled={pendingAction !== null}
					autoWidth>Envoyer le lien de confirmation</Button
				>
			</form>
		{:else}
			<GoogleConfirmation action="email" purpose="d'ajouter une adresse" {googleEnabled} />
		{/if}

		{#if status.email || status.pending_email}
			<details class="mt-6 text-sm text-slate-700 dark:text-slate-200">
				<summary class="cursor-pointer font-semibold">Retirer mon adresse email</summary>
				<form method="POST" action="?/removeEmail" class="mt-4 space-y-4 sm:max-w-xs" use:enhance={submitting}>
					<p>
						{status.email && status.pending_email
							? "L'adresse confirmée et celle en attente seront supprimées."
							: "L'adresse sera supprimée de votre compte."}
					</p>
					{@render passwordField('remove_email_current_password')}
					<Button
						variant="secondary"
						isLoading={pendingAction === '?/removeEmail'}
						disabled={pendingAction !== null}
						autoWidth>Retirer l'adresse</Button
					>
				</form>
			</details>
		{/if}
	{/if}
</section>
