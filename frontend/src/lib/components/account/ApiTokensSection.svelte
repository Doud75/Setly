<script lang="ts">
    import { untrack } from 'svelte';
    import { enhance } from '$app/forms';
    import Button from '$lib/components/ui/Button.svelte';
    import Input from '$lib/components/ui/Input.svelte';
    import RevokeTokenForm from '$lib/components/account/RevokeTokenForm.svelte';
    import { modalStore } from '$lib/stores/modalStore';
    import type { ApiToken, CreatedApiToken } from '$lib/types';

    const SCOPES = [
        { value: 'songs:read', label: 'Morceaux : lecture' },
        { value: 'songs:write', label: 'Morceaux : écriture' },
        {
            value: 'setlists:read',
            label: 'Setlists : lecture',
            hint: 'Inclut les morceaux et interludes des setlists (titre, tonalité, liens, script).'
        },
        { value: 'setlists:write', label: 'Setlists : écriture' },
        { value: 'interludes:read', label: 'Interludes : lecture' },
        { value: 'interludes:write', label: 'Interludes : écriture' },
        { value: 'bands:read', label: 'Groupes et membres : lecture' }
    ];

    let {
        tokens,
        createdToken,
        tokenError,
        revokeError,
        revokedTokenId
    }: {
        tokens: ApiToken[] | null;
        createdToken?: CreatedApiToken;
        tokenError?: string;
        revokeError?: string;
        revokedTokenId?: number;
    } = $props();

    let isCreating = $state(false);
    let copyStatus = $state<'idle' | 'copied' | 'failed'>('idle');

    // Le clair ne peut plus être récupéré : il reste affiché quand le résultat d'une
    // autre action (échec du changement de mot de passe, révocation d'un autre token)
    // remplace `form`. Un changement de mot de passe réussi redirige : il disparaît.
    let shownToken = $state(untrack(() => createdToken));

    $effect(() => {
        if (createdToken) {
            shownToken = createdToken;
            copyStatus = 'idle';
        }
    });

    $effect(() => {
        if (revokedTokenId !== undefined && revokedTokenId === untrack(() => shownToken?.id)) {
            shownToken = undefined;
        }
    });

    // Annonce pour les lecteurs d'écran, dans une zone toujours présente dans la page.
    let statusMessage = $derived.by(() => {
        if (!shownToken) return '';
        if (copyStatus === 'copied') return 'Token copié.';
        return `Token « ${shownToken.name} » créé. Copiez-le maintenant : il ne sera plus jamais affiché.`;
    });

    async function copyToken() {
        if (!shownToken) return;
        try {
            await navigator.clipboard.writeText(shownToken.token);
            copyStatus = 'copied';
        } catch {
            copyStatus = 'failed';
        }
    }

    function scopeLabel(scope: string): string {
        return SCOPES.find((s) => s.value === scope)?.label ?? scope;
    }

    function formatDate(date: string): string {
        return new Date(date).toLocaleDateString('fr-FR');
    }

    function isExpired(token: ApiToken): boolean {
        return token.expires_at !== null && new Date(token.expires_at) <= new Date();
    }
</script>

<section class="mx-auto mt-8 max-w-3xl rounded-xl bg-white p-6 shadow-lg dark:bg-slate-800">
    <h2 class="text-xl font-semibold text-slate-800 dark:text-slate-100">Accès API</h2>
    <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
        Un token d'accès permet à un script ou à un assistant d'utiliser l'API à votre place, dans les limites
        des autorisations choisies.
    </p>

    <p class="sr-only" role="status">{statusMessage}</p>

    {#if shownToken}
        <div class="mt-6 rounded-lg border border-amber-300 bg-amber-50 p-4 dark:border-amber-500/40 dark:bg-amber-500/10">
            <p class="text-sm font-semibold text-amber-900 dark:text-amber-200">
                Token « {shownToken.name} » créé
            </p>
            <p class="mt-1 text-sm text-amber-800 dark:text-amber-300">
                Copiez-le maintenant : il ne sera plus jamais affiché. Ne le partagez pas, il donne accès à vos données.
            </p>
            <div class="mt-3 flex gap-2">
                <input
                        type="text"
                        readonly
                        value={shownToken.token}
                        aria-label="Token en clair"
                        class="min-w-0 flex-1 rounded-lg border border-slate-300 bg-white px-3 py-2 font-mono text-xs text-slate-700 focus:outline-none dark:border-slate-600 dark:bg-slate-700 dark:text-slate-200"
                />
                <Button type="button" onclick={copyToken} autoWidth>
                    {copyStatus === 'copied' ? 'Copié' : 'Copier'}
                </Button>
            </div>
            {#if copyStatus === 'failed'}
                <p role="alert" class="mt-2 text-sm text-red-500">Copie impossible : sélectionnez le token et copiez-le à la main.</p>
            {/if}
        </div>
    {/if}

    {#if tokens === null}
        <p role="alert" class="mt-6 text-sm text-red-500">Impossible de charger vos tokens. Rechargez la page pour réessayer.</p>
    {:else if tokens.length === 0}
        <p class="mt-6 text-sm text-slate-500 dark:text-slate-400">Aucun token d'accès.</p>
    {:else}
        <ul class="mt-6 divide-y divide-slate-200 dark:divide-slate-700" aria-label="Tokens d'accès">
            {#each tokens as token (token.id)}
                <li class="flex items-start justify-between gap-3 py-4">
                    <div class="min-w-0">
                        <p class="font-semibold break-words text-slate-800 dark:text-slate-100">{token.name}</p>
                        <p class="font-mono text-xs text-slate-500 dark:text-slate-400">{token.prefix}…</p>
                        <p class="mt-1 text-sm text-slate-600 dark:text-slate-300">
                            {token.scopes.map(scopeLabel).join(', ')}
                        </p>
                        <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">
                            Créé le {formatDate(token.created_at)} ·
                            {#if token.expires_at === null}
                                Sans expiration
                            {:else if isExpired(token)}
                                <span class="font-semibold text-red-500">Expiré le {formatDate(token.expires_at)}</span>
                            {:else}
                                Expire le {formatDate(token.expires_at)}
                            {/if}
                            · {token.last_used_at ? `Dernier usage le ${formatDate(token.last_used_at)}` : 'Jamais utilisé'}
                        </p>
                    </div>
                    <button
                            type="button"
                            onclick={() => modalStore.open(RevokeTokenForm, { tokenId: token.id, tokenName: token.name })}
                            aria-label="Révoquer {token.name}"
                            class="shrink-0 rounded-md px-2 py-1 text-sm font-medium text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:bg-red-500/10"
                    >
                        Révoquer
                    </button>
                </li>
            {/each}
        </ul>
    {/if}

    {#if revokeError}
        <p role="alert" class="mt-2 text-sm text-red-500">{revokeError}</p>
    {/if}

    <h3 class="mt-8 text-lg font-semibold text-slate-800 dark:text-slate-100">Créer un token</h3>
    <form
            method="POST"
            action="?/createToken"
            class="mt-4 space-y-6"
            use:enhance={() => {
                isCreating = true;
                return async ({ update }) => {
                    await update();
                    isCreating = false;
                };
            }}
    >
        <Input label="Nom du token" id="token_name" name="token_name" placeholder="Mon script" maxlength={100} required />

        <fieldset>
            <legend class="text-sm font-medium text-slate-900 dark:text-slate-200">Autorisations</legend>
            <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">
                L'écriture inclut la lecture du même domaine.
            </p>
            <div class="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-2">
                {#each SCOPES as scope (scope.value)}
                    <div>
                        <label class="flex items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
                            <input
                                    type="checkbox"
                                    name="scopes"
                                    value={scope.value}
                                    aria-describedby={scope.hint ? 'setlists-read-hint' : undefined}
                                    class="h-4 w-4 rounded border-slate-300 accent-indigo-600"
                            />
                            {scope.label}
                        </label>
                        {#if scope.hint}
                            <p id="setlists-read-hint" class="ml-6 text-xs text-slate-500 dark:text-slate-400">{scope.hint}</p>
                        {/if}
                    </div>
                {/each}
            </div>
        </fieldset>

        <div>
            <label for="expiration" class="block text-sm font-medium text-slate-900 dark:text-slate-200">
                Durée de validité
            </label>
            <select
                    id="expiration"
                    name="expiration"
                    class="mt-2 block w-full rounded-md border-0 bg-white px-3 py-2 text-slate-900 shadow-sm ring-1 ring-inset ring-slate-300 focus:ring-2 focus:ring-inset focus:ring-indigo-500 dark:bg-slate-700 dark:text-white dark:ring-white/10"
            >
                <option value="30">30 jours</option>
                <option value="90" selected>90 jours</option>
                <option value="365">1 an</option>
                <option value="never">Sans expiration</option>
            </select>
        </div>

        {#if tokenError}
            <p role="alert" class="text-sm text-red-500">{tokenError}</p>
        {/if}

        <div class="flex justify-end">
            <Button isLoading={isCreating} autoWidth>Créer le token</Button>
        </div>
    </form>
</section>
