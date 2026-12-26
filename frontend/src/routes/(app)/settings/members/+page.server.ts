import { fail } from '@sveltejs/kit';
import { requireCurrentSession, withCurrentSession } from '$lib/server/currentSession';
import { loadInvitations } from '$lib/server/invitations';
import type { PendingInvitation } from '$lib/types';
import type { Actions, PageServerLoad } from './$types';

// Côté serveur, et pas dans `+page.ts`, pour que les échecs y soient journalisés.
export const load: PageServerLoad = async ({ fetch, locals, url }) => {
    // `+page.ts` écarte les autres cas.
    if (locals.user?.role !== 'admin' || !locals.activeBandId) {
        return { invitations: [] };
    }
    return {
        invitations: await withCurrentSession({ fetch, url }, (fetch) =>
            loadInvitations<PendingInvitation>(
                fetch,
                `/api/bands/${locals.activeBandId}/member-invitations`
            )
        )
    };
};

export const actions = requireCurrentSession({
    inviteMember: async ({ request, fetch, locals }) => {
        const data = await request.formData();
        const username = data.get('username')?.toString().trim();

        if (!username) {
            return fail(400, { inviteError: "Le nom d'utilisateur est requis." });
        }

        const response = await fetch(`/api/bands/${locals.activeBandId}/members`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ username })
        });
        const result = await response.json().catch(() => ({}));

        if (result.code === 'PASSWORD_REQUIRED') {
            return fail(404, {
                inviteError:
                    "Aucun compte ne porte ce nom. Envoyez plutôt à cette personne un lien d'invitation, depuis « Inviter par lien »."
            });
        }
        if (!response.ok) {
            return fail(response.status, { inviteError: result.error ?? "Impossible d'inviter cette personne." });
        }

        return { invitedUsername: result.username as string };
    },
    cancelInvitation: async ({ request, fetch, locals }) => {
        const data = await request.formData();
        const invitationId = Number(data.get('invitationId'));

        if (!invitationId) {
            return fail(400, { cancelError: 'Invitation manquante.' });
        }

        const response = await fetch(`/api/bands/${locals.activeBandId}/member-invitations/${invitationId}`, {
            method: 'DELETE'
        });

        // Pas un `fail` : la page doit se recharger pour montrer que la personne a répondu entre-temps.
        if (response.status === 404) {
            return { cancelError: "Cette invitation n'est plus en attente." };
        }
        if (!response.ok) {
            return fail(response.status, { cancelError: "Impossible d'annuler l'invitation. Réessayez." });
        }

        return { invitationCancelled: true };
    },
    removeMember: async ({ request, fetch, locals }) => {
        const bandId = locals.activeBandId;
        const data = await request.formData();
        const userId = data.get('userId');

        if (!userId) {
            return fail(400, { error: 'User ID manquant.' });
        }

        const response = await fetch(`/api/bands/${bandId}/members/${userId}`, {
            method: 'DELETE'
        });

        if (!response.ok) {
            const result = await response.json().catch(() => ({ error: 'Une erreur est survenue lors de la suppression.' }));
            return fail(response.status, { error: result.error });
        }

        return { removeSuccess: true, removedUserId: Number(userId) };
    },
    updateRole: async ({ request, fetch, locals }) => {
        const bandId = locals.activeBandId;
        const data = await request.formData();
        const userId = data.get('userId');
        const role = data.get('role');

        if (!userId || (role !== 'admin' && role !== 'member')) {
            return fail(400, { error: 'Requête invalide.' });
        }

        const response = await fetch(`/api/bands/${bandId}/members/${userId}/role`, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ role })
        });

        if (!response.ok) {
            const result = await response.json().catch(() => ({ error: 'Une erreur est survenue lors du changement de rôle.' }));
            return fail(response.status, { error: result.error });
        }

        return { roleSuccess: true, updatedUserId: Number(userId), newRole: role };
    }
} satisfies Actions);
