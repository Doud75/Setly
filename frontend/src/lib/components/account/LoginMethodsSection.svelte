<script lang="ts">
	import { enhance } from '$app/forms';
	import Input from '$lib/components/ui/Input.svelte';
	import Button from '$lib/components/ui/Button.svelte';
	import GoogleButton from '$lib/components/account/GoogleButton.svelte';
	import type { LoginMethods } from '$lib/types';

	let {
		methods,
		message,
		error
	}: { methods: LoginMethods | null; message?: string | null; error?: string } = $props();

	let isUnlinking = $state(false);

	let google = $derived(methods?.identities.find((identity) => identity.provider === 'google'));
	let canUnlink = $derived(methods && (methods.has_password || methods.identities.length > 1));
</script>

<section id="login-methods" class="mx-auto mt-8 max-w-3xl rounded-xl bg-white p-6 shadow-lg dark:bg-slate-800">
	<h2 class="text-xl font-semibold text-slate-800 dark:text-slate-100">Connexion</h2>
	<p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
		Liez un compte Google pour vous connecter sans mot de passe.
	</p>

	<p role="status" class="mt-4 text-sm text-slate-700 empty:hidden dark:text-slate-200">
		{message ?? ''}
	</p>

	{#if !methods}
		<p role="alert" class="mt-4 text-sm text-red-500">
			Impossible de charger vos moyens de connexion. Rechargez la page pour réessayer.
		</p>
	{:else if google}
		<div class="mt-4">
			<p class="font-semibold text-slate-800 dark:text-slate-100">Google</p>
			{#if google.email}
				<p class="text-sm break-all text-slate-600 dark:text-slate-300">{google.email}</p>
			{/if}
			<p class="text-xs text-slate-500 dark:text-slate-400">
				Lié le {new Date(google.created_at).toLocaleDateString('fr-FR')}
			</p>
		</div>
		{#if canUnlink}
			<form
				method="POST"
				action="?/unlinkGoogle"
				class="mt-4 space-y-4 sm:max-w-xs"
				use:enhance={() => {
					isUnlinking = true;
					return async ({ update }) => {
						await update();
						isUnlinking = false;
					};
				}}
			>
				{#if methods.has_password}
					<Input
						label="Mot de passe actuel"
						id="google_current_password"
						name="current_password"
						type="password"
						autocomplete="current-password"
						required
						togglePasswordVisibility={true}
					/>
				{/if}
				<Button variant="secondary" isLoading={isUnlinking} autoWidth>Délier Google</Button>
			</form>
		{:else}
			<p class="mt-2 text-sm text-slate-500 dark:text-slate-400">
				C'est votre seul moyen de connexion : définissez un mot de passe pour pouvoir le délier.
			</p>
		{/if}
	{:else}
		<div class="mt-4 sm:max-w-xs">
			<GoogleButton label="Lier un compte Google" mode="link" askPassword={methods.has_password} />
		</div>
	{/if}

	{#if error}
		<p role="alert" class="mt-2 text-sm text-red-500">{error}</p>
	{/if}
</section>
