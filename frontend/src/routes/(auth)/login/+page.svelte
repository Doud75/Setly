<script lang="ts">
    import Button from '$lib/components/ui/Button.svelte';
    import Input from '$lib/components/ui/Input.svelte';
    import { enhance } from '$app/forms';
    import { navigating } from '$app/stores';
    import { page } from '$app/state';
    import GoogleButton from '$lib/components/account/GoogleButton.svelte';
    import PasskeyLoginButton from '$lib/components/account/PasskeyLoginButton.svelte';
    import { googleMessage } from '$lib/googleMessages';
    import { requestPasskeyPrompt } from '$lib/passkeyPrompt';

    type ActionData = {
        error?: string;
        code?: string;
    } | null;

    let { form, data }: { form: ActionData; data: { redirectTo?: string; googleEnabled: boolean; passkeyEnabled: boolean; emailEnabled: boolean } } = $props();

    const errorMessages: Record<string, string> = {
        INVALID_CREDENTIALS: 'Identifiant ou mot de passe incorrect.',
        INVALID_REQUEST: 'Requête invalide. Vérifiez vos informations.',
        INTERNAL_ERROR: 'Une erreur serveur s\'est produite. Réessayez dans un instant.',
    };

    const notice = $derived(
        page.url.searchParams.get('password') === 'changed'
            ? 'Votre mot de passe a été modifié. Connectez-vous avec le nouveau.'
            : googleMessage(page.url)
    );

    const errorMessage = $derived(
        form
            ? (form.code && errorMessages[form.code]) ?? form.error ?? 'Une erreur inattendue s\'est produite.'
            : null
    );
</script>

<div class="space-y-6">
    <div>
        <h2 class="text-center text-2xl font-bold leading-9 tracking-tight text-slate-900 dark:text-white">
            Se connecter
        </h2>
    </div>

    {#if !form && notice}
        <p role="status" class="rounded-md bg-slate-100 p-3 text-center text-sm font-medium text-slate-700 dark:bg-slate-700 dark:text-slate-200">
            {notice}
        </p>
    {/if}

    <form
        method="POST"
        class="space-y-6"
        use:enhance={() => async ({ result, update }) => {
            if (result.type === 'redirect' && data.passkeyEnabled) requestPasskeyPrompt();
            await update();
        }}
    >
        {#if data.redirectTo}
            <input type="hidden" name="redirectTo" value={data.redirectTo} />
        {/if}
        <Input
            label="Nom d'utilisateur"
            id="username"
            name="username"
            autocomplete={data.passkeyEnabled ? 'username webauthn' : 'username'}
            required
        />
        <Input label="Mot de passe" id="password" name="password" type="password" autocomplete="current-password" required togglePasswordVisibility={true}/>
        {#if data.emailEnabled}
            <p class="text-right text-sm">
                <a href="/forgot-password" class="font-semibold text-indigo-500 hover:text-indigo-400">Mot de passe oublié ?</a>
            </p>
        {/if}

        {#if errorMessage}
            <p class="rounded-md bg-red-50 p-3 text-center text-sm font-medium text-red-600 dark:bg-red-900/20 dark:text-red-400">
                {errorMessage}
            </p>
        {/if}

        <Button isLoading={$navigating?.type === 'form'}>
            {#if $navigating?.type === 'form'}
                Connexion...
            {:else}
                Se connecter
            {/if}
        </Button>
    </form>

    {#if data.passkeyEnabled}
        <PasskeyLoginButton redirectTo={data.redirectTo} />
    {/if}

    {#if data.googleEnabled}
        <GoogleButton redirectTo={data.redirectTo} />
    {/if}

    <p class="mt-8 text-center text-sm text-slate-500 dark:text-slate-400">
        Pas de compte ? <a href="/signup" class="font-semibold leading-6 text-indigo-500 hover:text-indigo-400">Créez un groupe</a>.
    </p>
</div>