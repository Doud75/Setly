<script lang="ts">
    import { enhance } from '$app/forms';
    import Button from '$lib/components/ui/Button.svelte';
    import Input from '$lib/components/ui/Input.svelte';

    type InviteResult = {
        inviteError?: string;
        invitedUsername?: string;
    };

    let { result }: { result: InviteResult | null } = $props();

    let isInviting = $state(false);
</script>

<div class="rounded-xl bg-white p-6 shadow-lg dark:bg-slate-800">
    <h2 class="text-xl font-semibold text-slate-800 dark:text-slate-100">Inviter par nom d'utilisateur</h2>
    <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
        La personne devra accepter l'invitation avant de rejoindre le groupe.
    </p>
    <form
        method="POST"
        action="?/inviteMember"
        class="mt-4 space-y-4"
        use:enhance={() => {
            isInviting = true;
            return async ({ update }) => {
                await update();
                isInviting = false;
            };
        }}
    >
        <Input label="Nom d'utilisateur" id="invite-username" name="username" autocomplete="off" required />
        <Button isLoading={isInviting}>Inviter</Button>
    </form>

    <div role="status">
        {#if result?.invitedUsername}
            <p class="mt-4 text-sm text-teal-700 dark:text-teal-300">
                Invitation en attente : <strong>{result.invitedUsername}</strong> rejoindra le groupe après l'avoir acceptée.
            </p>
        {/if}
    </div>
    {#if result?.inviteError}
        <p role="alert" class="mt-4 text-sm text-red-500">{result.inviteError}</p>
    {/if}
</div>
