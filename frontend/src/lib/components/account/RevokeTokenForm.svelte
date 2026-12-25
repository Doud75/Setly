<script lang="ts">
    import { onDestroy } from 'svelte';
    import { enhance } from '$app/forms';
    import Button from '$lib/components/ui/Button.svelte';

    let {
        tokenId,
        tokenName,
        close
    }: {
        tokenId: number;
        tokenName: string;
        close: () => void;
    } = $props();

    let isSubmitting = $state(false);

    // `close` ferme la modale courante, quelle qu'elle soit : une réponse tardive ne
    // doit pas en fermer une autre, ouverte entre-temps.
    let isMounted = true;
    onDestroy(() => (isMounted = false));
</script>

<h3 class="text-lg font-semibold text-slate-900 dark:text-white">Révoquer le token</h3>
<p class="mt-2 text-sm text-slate-500 dark:text-slate-400">
    Êtes-vous sûr de vouloir révoquer le token <span class="font-bold">"{tokenName}"</span> ? Les
    applications qui l'utilisent perdront immédiatement leur accès. Cette action est irréversible.
</p>
<form
        method="POST"
        action="?/revokeToken"
        class="mt-6"
        use:enhance={() => {
            isSubmitting = true;
            return async ({ update }) => {
                await update();
                isSubmitting = false;
                if (isMounted) close();
            };
        }}
>
    <input type="hidden" name="token_id" value={tokenId} />
    <div class="flex justify-end gap-3">
        <Button type="button" variant="secondary" onclick={close} autoWidth>Annuler</Button>
        <button
                type="submit"
                disabled={isSubmitting}
                class="flex w-auto justify-center rounded-md bg-red-600 px-4 py-2.5 text-sm font-semibold text-white shadow-sm transition-colors hover:bg-red-500 disabled:cursor-not-allowed disabled:opacity-60"
        >
            {isSubmitting ? 'Révocation...' : 'Confirmer la révocation'}
        </button>
    </div>
</form>
