<script lang="ts">
    import Input from '$lib/components/ui/Input.svelte';
    import Button from '$lib/components/ui/Button.svelte';
    import { enhance } from '$app/forms';
    import ApiTokensSection from '$lib/components/account/ApiTokensSection.svelte';
    import EmailSection from '$lib/components/account/EmailSection.svelte';
    import GoogleConfirmation from '$lib/components/account/GoogleConfirmation.svelte';
    import LoginMethodsSection from '$lib/components/account/LoginMethodsSection.svelte';
    import { page } from '$app/state';
    import { googleMessage } from '$lib/googleMessages';
    import type { ActionData, PageData } from './$types';

    let { data, form }: { data: PageData; form: ActionData } = $props();

    let isSubmitting = $state(false);

    // Moyens de connexion inconnus : le formulaire habituel, que le backend contrôle.
    let hasPassword = $derived(data.loginMethods?.has_password ?? true);

    // Google désactivé, ce compte lié ne permet plus de se connecter.
    let linkedGoogle = $derived(
        data.googleEnabled
            ? data.loginMethods?.identities.find((identity) => identity.provider === 'google')
            : undefined
    );

    // Après un refus, la page n'est pas rechargée : la confirmation n'y vaut plus rien.
    let confirmedAction = $derived(form?.confirmationNeeded ? null : data.confirmedAction);

    let recoveryEmail = $derived(data.emailStatus?.email || data.emailStatus?.pending_email);

    // `?google=` reste dans l'URL : il ne décrit plus rien après une action sur la page.
    let googleStatus = $derived.by(() => {
        if (form?.googleUnlinked) return 'Votre compte Google est délié.';
        // Avec `action`, c'est la section concernée qui l'affiche.
        if (form || page.url.searchParams.has('action')) return null;
        return googleMessage(page.url);
    });
</script>

<div class="container mx-auto px-4 sm:px-6">
    <header class="mb-8">
        <h1 class="text-3xl font-bold tracking-tight text-slate-900 dark:text-white">
            Mon Compte
        </h1>
        <div class="mt-2 flex items-center gap-4 text-sm text-slate-500 dark:text-slate-400">
            <a href="/" class="hover:underline">&larr; Retour à l'accueil</a>
        </div>
    </header>

    <div id="password" class="rounded-xl mx-auto max-w-3xl bg-white p-6 shadow-lg dark:bg-slate-800">
        <h2 class="text-xl font-semibold text-slate-800 dark:text-slate-100">
            {hasPassword ? 'Changer de mot de passe' : 'Définir un mot de passe'}
        </h2>
        <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
            Vos autres appareils seront déconnectés. Vos tokens d'accès API seront révoqués : il faudra en
            créer de nouveaux.
        </p>
        {#if linkedGoogle}
            <p class="mt-3 rounded-md bg-amber-50 p-3 text-sm break-words text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">
                Le compte Google {#if linkedGoogle.email}<strong>{linkedGoogle.email}</strong>{:else}lié{/if} pourra
                toujours se connecter à ce compte Setly après le changement. S'il n'est pas à vous,
                <a href="#login-methods" class="font-semibold underline">déliez-le</a>{hasPassword
                    ? '.'
                    : ' dès que votre mot de passe est défini.'}
            </p>
        {/if}
        {#if data.passkeys?.length}
            <p class="mt-3 rounded-md bg-amber-50 p-3 text-sm break-words text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">
                {data.passkeys.length === 1
                    ? 'La passkey de ce compte permettra'
                    : `Les ${data.passkeys.length} passkeys de ce compte permettront`} toujours de s'y connecter après
                le changement. Si une passkey n'est pas à vous,
                <a href="#passkeys" class="font-semibold underline">supprimez-la</a>.
            </p>
        {/if}
        {#if recoveryEmail}
            <p class="mt-3 rounded-md bg-amber-50 p-3 text-sm break-words text-amber-800 dark:bg-amber-900/20 dark:text-amber-300">
                {#if data.emailStatus?.email}
                    {#if data.emailStatus.removed_on_password_change}
                        L'adresse email <strong class="break-all">{data.emailStatus.email}</strong> sera retirée : un
                        administrateur a créé ce compte et a pu la choisir. Vous pourrez l'ajouter de nouveau ensuite.
                    {:else}
                        L'adresse email <strong class="break-all">{data.emailStatus.email}</strong> restera liée à ce
                        compte Setly après le changement.
                    {/if}
                {/if}
                {#if data.emailStatus?.pending_email}
                    La confirmation de l'adresse email
                    <strong class="break-all">{data.emailStatus.pending_email}</strong> sera annulée : il faudra la
                    redemander.
                {/if}
                Si une adresse affichée ici n'est pas à vous,
                <a href="#email" class="font-semibold underline">retirez-la</a>.
            </p>
        {/if}
        {#if form?.error}
            <p role="alert" class="mt-4 text-sm text-red-500">{form.error}</p>
        {/if}
        {#if hasPassword || confirmedAction === 'password'}
            <form
                    method="POST"
                    action={hasPassword ? '?/changePassword' : '?/setPassword'}
                    class="mt-6 space-y-6"
                    use:enhance={() => {
                    isSubmitting = true;
                    return async ({ update }) => {
                        await update();
                        isSubmitting = false;
                    };
                }}
            >
                <fieldset disabled={isSubmitting} class="contents">
                    {#if hasPassword}
                        <Input
                                label="Ancien mot de passe"
                                id="current_password"
                                name="current_password"
                                type="password"
                                required
                                togglePasswordVisibility={true}
                        />
                    {/if}
                    <Input
                            label="Nouveau mot de passe"
                            id="new_password"
                            name="new_password"
                            type="password"
                            required
                            togglePasswordVisibility={true}
                    />
                    <Input
                            label="Confirmer le nouveau mot de passe"
                            id="confirm_password"
                            name="confirm_password"
                            type="password"
                            required
                            togglePasswordVisibility={true}
                    />
                </fieldset>

                <div class="flex justify-end pt-4">
                    <Button isLoading={isSubmitting} autoWidth>
                        Sauvegarder
                    </Button>
                </div>
            </form>
        {:else}
            <GoogleConfirmation
                    action="password"
                    purpose="d'en définir un"
                    googleEnabled={data.googleEnabled}
            />
        {/if}
    </div>

    {#if data.googleEnabled || data.passkeyEnabled}
        <LoginMethodsSection
                methods={data.loginMethods}
                googleEnabled={data.googleEnabled}
                passkeyEnabled={data.passkeyEnabled}
                passkeys={data.passkeys}
                isConfirmed={confirmedAction === 'passkey'}
                message={googleStatus}
                error={form?.unlinkError}
                passkeyMessage={form?.passkeyMessage}
                passkeyError={form?.passkeyError}
        />
    {/if}

    {#if data.emailEnabled}
        <EmailSection
                status={data.emailStatus}
                {hasPassword}
                googleEnabled={data.googleEnabled}
                isConfirmed={confirmedAction === 'email'}
                message={form?.emailMessage}
                error={form?.emailError}
        />
    {/if}

    <ApiTokensSection
            tokens={data.apiTokens}
            createdToken={form?.createdToken}
            tokenError={form?.tokenError}
            revokeError={form?.revokeError}
            revokedTokenId={form?.revokedTokenId}
    />
</div>
