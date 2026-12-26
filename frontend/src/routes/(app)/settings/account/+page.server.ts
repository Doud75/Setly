import { fail, redirect, type Cookies } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import type { ApiToken, CreatedApiToken, LoginMethods } from '$lib/types';
import { requireCurrentSession, withCurrentSession } from '$lib/server/currentSession';
import { isGoogleEnabled } from '$lib/server/google';
import { clearSessionCookies, setSessionCookies, type SessionResponse } from '$lib/server/session';

const EXPIRATIONS: Record<string, number | null> = { '30': 30, '90': 90, '365': 365, never: null };

// Un échec de chargement ne doit pas bloquer le reste de la page.
async function loadOrNull<T>(fetch: typeof globalThis.fetch, path: string): Promise<T | null> {
    try {
        const response = await fetch(path);
        if (response.ok) return (await response.json()) as T;
    } catch (e) {
        console.error(`Failed to load ${path}:`, e);
    }
    return null;
}

/**
 * Le backend a fermé toutes les sessions du compte. Installe celle qu'il a ouverte pour ce
 * navigateur ; sans elle, le mot de passe a bien changé mais il faut se reconnecter.
 */
async function finishPasswordChange(response: Response, cookies: Cookies): Promise<never> {
    const result: { session?: SessionResponse | null } | null = await response.json().catch(() => null);
    if (!result?.session) {
        clearSessionCookies(cookies);
        throw redirect(303, '/login?password=changed');
    }
    setSessionCookies(cookies, result.session, cookies.get('active_band_id'));
    throw redirect(303, '/');
}

export const load: PageServerLoad = async ({ fetch, url, locals }) => {
    // Une navigation côté client ne relance pas le layout, qui fait le même contrôle.
    if (!locals.user) throw redirect(303, '/login');

    const [apiTokens, loginMethods] = await withCurrentSession({ fetch, url }, (fetch) =>
        Promise.all([
            loadOrNull<ApiToken[]>(fetch, '/api/user/api-tokens'),
            loadOrNull<LoginMethods>(fetch, '/api/user/identities')
        ])
    );
    return { apiTokens, loginMethods, googleEnabled: isGoogleEnabled() };
};

export const actions = requireCurrentSession({
    changePassword: async ({ request, fetch, cookies }) => {
        const data = await request.formData();
        const currentPassword = data.get('current_password');
        const newPassword = data.get('new_password');
        const confirmPassword = data.get('confirm_password');

        if (!currentPassword || !newPassword || !confirmPassword) {
            return fail(400, { error: 'Tous les champs sont requis.' });
        }

        if (newPassword !== confirmPassword) {
            return fail(400, { error: 'Les nouveaux mots de passe ne correspondent pas.' });
        }

        const response = await fetch('/api/user/password', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                current_password: currentPassword,
                new_password: newPassword,
                refresh_token: cookies.get('refresh_token')
            })
        });

        if (!response.ok) {
            if (response.status === 401) {
                return fail(401, { error: 'Votre ancien mot de passe est incorrect.' });
            }
            const result = await response.json();
            return fail(response.status, { error: result.error || 'Une erreur est survenue.' });
        }

        return finishPasswordChange(response, cookies);
    },

    // Compte créé avec Google. Le backend refuse si un mot de passe existe déjà.
    setPassword: async ({ request, fetch, cookies }) => {
        const data = await request.formData();
        const newPassword = data.get('new_password');
        const confirmPassword = data.get('confirm_password');

        if (!newPassword || !confirmPassword) {
            return fail(400, { error: 'Tous les champs sont requis.' });
        }
        if (newPassword !== confirmPassword) {
            return fail(400, { error: 'Les mots de passe ne correspondent pas.' });
        }

        const response = await fetch('/api/user/password', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ new_password: newPassword, refresh_token: cookies.get('refresh_token') })
        });

        if (!response.ok) {
            const result = await response.json().catch(() => null);
            if (result?.code === 'WRONG_CURRENT_PASSWORD') {
                return fail(409, { error: 'Votre compte a déjà un mot de passe. Rechargez la page.' });
            }
            return fail(response.status, { error: result?.error || 'Une erreur est survenue.' });
        }

        return finishPasswordChange(response, cookies);
    },

    unlinkGoogle: async ({ request, fetch }) => {
        const data = await request.formData();
        try {
            const response = await fetch('/api/user/identities/google', {
                method: 'DELETE',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ current_password: data.get('current_password') ?? '' })
            });

            // NOT_FOUND : déjà délié (autre onglet, par exemple). Le résultat voulu est atteint.
            if (!response.ok) {
                const result = await response.json().catch(() => null);
                if (result?.code !== 'NOT_FOUND') {
                    return fail(response.status, { unlinkError: result?.error || 'Impossible de délier Google.' });
                }
            }

            return { googleUnlinked: true };
        } catch (e) {
            console.error('Failed to unlink Google:', e);
            return fail(500, { unlinkError: 'Impossible de délier Google.' });
        }
    },

    createToken: async ({ request, fetch }) => {
        const data = await request.formData();
        const name = String(data.get('token_name') ?? '').trim();
        const scopes = data.getAll('scopes').map(String);
        const expiration = String(data.get('expiration') ?? '');

        if (!name) {
            return fail(400, { tokenError: 'Le nom du token est requis.' });
        }
        if (scopes.length === 0) {
            return fail(400, { tokenError: 'Sélectionnez au moins une autorisation.' });
        }
        if (!Object.hasOwn(EXPIRATIONS, expiration)) {
            return fail(400, { tokenError: 'Durée de validité invalide.' });
        }

        try {
            const response = await fetch('/api/user/api-tokens', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ name, scopes, expires_in_days: EXPIRATIONS[expiration] })
            });

            if (!response.ok) {
                const result = await response.json().catch(() => null);
                return fail(response.status, { tokenError: result?.error || 'Impossible de créer le token.' });
            }

            return { createdToken: (await response.json()) as CreatedApiToken };
        } catch (e) {
            console.error('Failed to create API token:', e);
            return fail(500, { tokenError: 'Impossible de créer le token.' });
        }
    },

    revokeToken: async ({ request, fetch }) => {
        const data = await request.formData();
        const id = Number(data.get('token_id'));

        if (!Number.isInteger(id) || id <= 0) {
            return fail(400, { revokeError: 'Token invalide.' });
        }

        try {
            const response = await fetch(`/api/user/api-tokens/${id}`, { method: 'DELETE' });

            // 404 : déjà révoqué (autre onglet, par exemple). Le résultat voulu est atteint.
            if (!response.ok && response.status !== 404) {
                const result = await response.json().catch(() => null);
                return fail(response.status, { revokeError: result?.error || 'Impossible de révoquer le token.' });
            }

            return { revokedTokenId: id };
        } catch (e) {
            console.error('Failed to revoke API token:', e);
            return fail(500, { revokeError: 'Impossible de révoquer le token.' });
        }
    }
} satisfies Actions);
