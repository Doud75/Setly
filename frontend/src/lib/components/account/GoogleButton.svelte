<script lang="ts">
	import { page } from '$app/state';
	import type { ConfirmedAction } from '$lib/confirmedAction';
	import Input from '$lib/components/ui/Input.svelte';

	let {
		label = 'Continuer avec Google',
		mode = 'login',
		action,
		redirectTo,
		askPassword = false
	}: {
		label?: string;
		mode?: 'login' | 'link' | 'confirm';
		/** Action à confirmer, avec le mode `confirm`. */
		action?: ConfirmedAction;
		redirectTo?: string;
		askPassword?: boolean;
	} = $props();
</script>

<form method="POST" action="/auth/google" class="space-y-4">
	<input type="hidden" name="mode" value={mode} />
	<input type="hidden" name="from" value={page.url.pathname} />
	{#if action}
		<input type="hidden" name="action" value={action} />
	{/if}
	{#if redirectTo}
		<input type="hidden" name="redirectTo" value={redirectTo} />
	{/if}
	{#if askPassword}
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
	<button
		type="submit"
		class="flex w-full items-center justify-center gap-3 rounded-md border border-slate-300 bg-white px-4 py-2.5 text-sm font-semibold text-slate-700 shadow-sm transition-colors hover:bg-slate-50 focus:ring-2 focus:ring-indigo-500 focus:ring-offset-2 focus:outline-none dark:border-slate-600 dark:bg-slate-700 dark:text-slate-200 dark:hover:bg-slate-600 dark:focus:ring-offset-slate-800"
	>
		<svg class="h-5 w-5" viewBox="0 0 24 24" aria-hidden="true">
			<path
				fill="#4285F4"
				d="M22.56 12.25c0-.78-.07-1.53-.2-2.25H12v4.26h5.92a5.06 5.06 0 0 1-2.2 3.32v2.77h3.57c2.08-1.92 3.27-4.74 3.27-8.1z"
			/>
			<path
				fill="#34A853"
				d="M12 23c2.97 0 5.46-.98 7.28-2.66l-3.57-2.77c-.98.66-2.23 1.06-3.71 1.06-2.86 0-5.29-1.93-6.16-4.53H2.18v2.84A11 11 0 0 0 12 23z"
			/>
			<path
				fill="#FBBC05"
				d="M5.84 14.1a6.6 6.6 0 0 1 0-4.2V7.06H2.18a11 11 0 0 0 0 9.88l3.66-2.84z"
			/>
			<path
				fill="#EA4335"
				d="M12 5.38c1.62 0 3.06.56 4.21 1.64l3.15-3.15C17.45 2.09 14.97 1 12 1A11 11 0 0 0 2.18 7.06l3.66 2.84C6.71 7.31 9.14 5.38 12 5.38z"
			/>
		</svg>
		{label}
	</button>
</form>
