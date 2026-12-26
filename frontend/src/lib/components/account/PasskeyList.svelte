<script lang="ts">
	import { onMount } from 'svelte';
	import { browserSupportsWebAuthn } from '@simplewebauthn/browser';
	import { invalidateAll } from '$app/navigation';
	import Button from '$lib/components/ui/Button.svelte';
	import Input from '$lib/components/ui/Input.svelte';
	import GoogleConfirmation from '$lib/components/account/GoogleConfirmation.svelte';
	import DeletePasskeyForm from '$lib/components/account/DeletePasskeyForm.svelte';
	import RenamePasskeyForm from '$lib/components/account/RenamePasskeyForm.svelte';
	import { addErrorMessage, addPasskey, deviceName, isCancelled, PasskeyError } from '$lib/passkey';
	import { modalStore } from '$lib/stores/modalStore';
	import type { Passkey } from '$lib/types';

	const MAX_PASSKEYS = 10; // même limite que le backend

	let {
		passkeys,
		hasPassword,
		googleEnabled,
		isConfirmed,
		isDeletable,
		message,
		error
	}: {
		passkeys: Passkey[] | null;
		hasPassword: boolean;
		googleEnabled: boolean;
		isConfirmed: boolean;
		isDeletable: boolean;
		message?: string;
		error?: string;
	} = $props();

	// Inconnu tant que le navigateur n'est pas interrogé.
	let supported = $state<boolean | null>(null);
	let isAdding = $state(false);
	let name = $state('');
	let password = $state('');
	// Résultat de l'ajout, ou null quand c'est celui d'une action sur la page qui compte.
	let added = $state<{ notice?: string; error?: string } | null>(null);

	onMount(() => {
		supported = browserSupportsWebAuthn();
		name = deviceName();
	});

	$effect(() => {
		if (message || error) added = null;
	});

	async function add(event: SubmitEvent) {
		event.preventDefault();
		if (isAdding) return;
		isAdding = true;
		added = null;
		try {
			const passkey = await addPasskey(name, password);
			added = { notice: `La passkey « ${passkey.name} » est ajoutée.` };
			await invalidateAll();
		} catch (reason) {
			if (isCancelled(reason)) {
				added = { notice: "Ajout interrompu : aucune passkey n'a été ajoutée." };
			} else {
				added = { error: addErrorMessage(reason) };
			}
			// La confirmation par Google ne sert qu'une fois, même après une annulation. Session
			// expirée : le rechargement la renouvelle ou mène à la connexion.
			const isOutdated =
				reason instanceof PasskeyError && ['SESSION_OUTDATED', 'UNAUTHORIZED'].includes(reason.code ?? '');
			if (!hasPassword || isOutdated) await invalidateAll();
		} finally {
			password = '';
			isAdding = false;
		}
	}

	const formatDate = (date: string) => new Date(date).toLocaleDateString('fr-FR');
	const actionClasses = 'rounded-md px-2 py-1 text-sm font-medium';
</script>

<div id="passkeys" class="mt-8">
	<h3 class="text-lg font-semibold text-slate-800 dark:text-slate-100">Passkeys</h3>
	<p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
		Une passkey remplace le mot de passe par Face ID, Touch ID, votre empreinte ou le code de votre
		appareil. Votre gestionnaire de mots de passe peut la retrouver sur vos autres appareils.
	</p>

	<p role="status" class="mt-4 text-sm text-slate-700 empty:hidden dark:text-slate-200">
		{(added ? added.notice : message) ?? ''}
	</p>
	{#if added ? added.error : error}
		<p role="alert" class="mt-4 text-sm text-red-500">{added ? added.error : error}</p>
	{/if}

	{#if passkeys === null}
		<p role="alert" class="mt-4 text-sm text-red-500">
			Impossible de charger vos passkeys. Rechargez la page pour réessayer.
		</p>
	{:else if passkeys.length === 0}
		<p class="mt-4 text-sm text-slate-500 dark:text-slate-400">Aucune passkey.</p>
	{:else}
		<ul class="mt-4 divide-y divide-slate-200 dark:divide-slate-700" aria-label="Passkeys">
			{#each passkeys as passkey (passkey.id)}
				<li class="flex flex-wrap items-start justify-between gap-3 py-4">
					<div class="min-w-0">
						<p class="font-semibold break-words text-slate-800 dark:text-slate-100">{passkey.name}</p>
						<p class="mt-1 text-xs text-slate-500 dark:text-slate-400">
							Ajoutée le {formatDate(passkey.created_at)} · {passkey.last_used_at
								? `Dernière utilisation le ${formatDate(passkey.last_used_at)}`
								: 'Jamais utilisée'}
						</p>
					</div>
					<div class="flex shrink-0 gap-1">
						<button
							type="button"
							onclick={() => modalStore.open(RenamePasskeyForm, { passkey })}
							aria-label="Renommer {passkey.name}"
							class="{actionClasses} text-indigo-600 hover:bg-indigo-50 dark:text-indigo-400 dark:hover:bg-indigo-500/10"
						>
							Renommer
						</button>
						{#if isDeletable}
							<button
								type="button"
								onclick={() => modalStore.open(DeletePasskeyForm, { passkey, hasPassword })}
								aria-label="Supprimer {passkey.name}"
								class="{actionClasses} text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-500/10"
							>
								Supprimer
							</button>
						{/if}
					</div>
				</li>
			{/each}
		</ul>
		{#if !isDeletable}
			<p class="mt-2 text-sm text-slate-500 dark:text-slate-400">
				C'est votre seul moyen de connexion : définissez un mot de passe ou ajoutez une autre passkey
				pour pouvoir la supprimer.
			</p>
		{/if}
	{/if}

	{#if supported === false}
		<p class="mt-4 text-sm text-slate-500 dark:text-slate-400">
			Ce navigateur ne permet pas d'ajouter une passkey.
		</p>
	{:else if passkeys && passkeys.length >= MAX_PASSKEYS}
		<p class="mt-4 text-sm text-slate-500 dark:text-slate-400">
			Vous avez {MAX_PASSKEYS} passkeys, le maximum. Supprimez-en une pour en ajouter une autre.
		</p>
	{:else if supported && passkeys && !hasPassword && !isConfirmed}
		<GoogleConfirmation action="passkey" purpose="d'ajouter une passkey" {googleEnabled} />
	{:else if supported && passkeys}
		<form onsubmit={add} class="mt-6 space-y-4 sm:max-w-xs">
			<Input
				label="Nom de la nouvelle passkey"
				id="passkey_name"
				name="name"
				maxlength={100}
				autocomplete="off"
				required
				bind:value={name}
			/>
			{#if hasPassword}
				<Input
					label="Mot de passe actuel"
					id="passkey_current_password"
					name="current_password"
					type="password"
					autocomplete="current-password"
					required
					togglePasswordVisibility={true}
					bind:value={password}
				/>
			{/if}
			<Button isLoading={isAdding} autoWidth>Ajouter une passkey</Button>
		</form>
	{/if}
</div>
