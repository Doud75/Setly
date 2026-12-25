<script lang="ts">
    import { enhance } from '$app/forms';
    import type { ReceivedInvitation } from '$lib/types';

    let { invitations }: { invitations: ReceivedInvitation[] } = $props();

    let isResponding = $state(false);

    function respond({ cancel }: { cancel: () => void }) {
        if (isResponding) return cancel();
        isResponding = true;
        return async ({ update }: { update: () => Promise<void> }) => {
            await update();
            isResponding = false;
        };
    }
</script>

{#if invitations.length > 0}
    <section aria-labelledby="received-invitations" class="mb-8">
        <h2 id="received-invitations" class="text-lg font-semibold text-slate-900 dark:text-white">
            Invitations reçues
        </h2>
        <ul class="mt-3 space-y-3">
            {#each invitations as invitation (invitation.id)}
                <li class="flex flex-wrap items-center justify-between gap-4 rounded-xl border border-indigo-200 bg-white p-5 shadow-sm dark:border-indigo-500/40 dark:bg-slate-800">
                    <div class="min-w-0">
                        <p class="break-words font-semibold text-slate-900 dark:text-white">{invitation.band_name}</p>
                        {#if invitation.invited_by}
                            <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
                                {invitation.invited_by} vous invite à rejoindre ce groupe.
                            </p>
                        {/if}
                    </div>
                    <div class="flex gap-3">
                        <form method="POST" action="?/declineInvitation" use:enhance={respond}>
                            <input type="hidden" name="invitationId" value={invitation.id} />
                            <button
                                type="submit"
                                disabled={isResponding}
                                aria-label="Refuser l'invitation de {invitation.band_name}"
                                class="rounded-lg border border-slate-300 px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50 dark:border-slate-600 dark:text-slate-300 dark:hover:bg-slate-700"
                            >
                                Refuser
                            </button>
                        </form>
                        <form method="POST" action="?/acceptInvitation" use:enhance={respond}>
                            <input type="hidden" name="invitationId" value={invitation.id} />
                            <button
                                type="submit"
                                disabled={isResponding}
                                aria-label="Accepter l'invitation de {invitation.band_name}"
                                class="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-semibold text-white shadow-sm transition-colors hover:bg-indigo-500 disabled:opacity-50"
                            >
                                Accepter
                            </button>
                        </form>
                    </div>
                </li>
            {/each}
        </ul>
    </section>
{/if}
