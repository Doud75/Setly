<script lang="ts">
    import { enhance } from '$app/forms';
    import type { PendingInvitation } from '$lib/types';

    let { invitations }: { invitations: PendingInvitation[] } = $props();

    const formatDate = (date: string) =>
        new Date(date).toLocaleDateString('fr-FR', { day: 'numeric', month: 'long', year: 'numeric' });
</script>

{#if invitations.length > 0}
    <section aria-labelledby="pending-invitations" class="mt-6 rounded-xl bg-white p-6 shadow-lg dark:bg-slate-800">
        <h2 id="pending-invitations" class="text-xl font-semibold text-slate-800 dark:text-slate-100">
            Invitations en attente ({invitations.length})
        </h2>
        <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
            Ces personnes n'ont pas accès au groupe tant qu'elles n'ont pas accepté.
        </p>
        <ul class="mt-4 divide-y divide-slate-200 dark:divide-slate-700">
            {#each invitations as invitation (invitation.id)}
                <li class="flex items-center justify-between gap-3 py-4">
                    <div>
                        <p class="font-semibold text-slate-800 dark:text-slate-100">{invitation.username}</p>
                        <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
                            Invitation envoyée le {formatDate(invitation.created_at)}
                        </p>
                    </div>
                    <form method="POST" action="?/cancelInvitation" use:enhance>
                        <input type="hidden" name="invitationId" value={invitation.id} />
                        <button
                            type="submit"
                            aria-label="Annuler l'invitation de {invitation.username}"
                            class="rounded-md px-2 py-1 text-xs font-medium text-slate-600 hover:bg-red-50 hover:text-red-600 dark:text-slate-300 dark:hover:bg-red-500/10 dark:hover:text-red-400"
                        >
                            Annuler
                        </button>
                    </form>
                </li>
            {/each}
        </ul>
    </section>
{/if}
