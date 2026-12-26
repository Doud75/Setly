import { fail, redirect, type Cookies } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import type { ApiToken, CreatedApiToken, EmailStatus, LoginMethods, Passkey } from '$lib/types';
import { requireCurrentSession, withCurrentSession } from '$lib/server/currentSession';
import { isGoogleEnabled } from '$lib/server/google';
import { clearSessionCookies, setSessionCookies, type SessionResponse } from '$lib/server/session';
import {
    confirmationFor,
    CONFIRMATION_REQUIRED,
    forgetUsedConfirmation,
    googleConfirmation
} from '$lib/server/googleConfirmation';
import { validateEmail } from '$lib/validation';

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

/** `enabled` est faux quand le backend n'a pas activé les passkeys : la route n'existe pas. */
async function loadPasskeys(fetch: typeof globalThis.fetch): Promise<{ enabled: boolean; list: Passkey[] | null }> {
    try {
        const response = await fetch('/api/user/passkeys');
        if (response.status === 404) return { enabled: false, list: null };
        if (response.ok) return { enabled: true, list: await response.json() };
    } catch (e) {
        console.error('Failed to load the passkeys:', e);
    }
    return { enabled: true, list: null };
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

type EmailCall = { path: string; method: string; body?: Record<string, unknown> };

/** Appelle une route de l'email et retourne sa réponse, ou de quoi afficher l'échec. */
async function callEmailApi(fetch: typeof globalThis.fetch, { path, method, body }: EmailCall) {
    try {
        const response = await fetch(path, {
            method,
            headers: { 'Content-Type': 'application/json' },
            body: body && JSON.stringify(body)
        });
        if (response.status === 204) return { result: null };
        const result = await response.json().catch(() => null);
        if (response.ok) return { result };
        return {
            failure: fail(response.status, {
                emailError: String(result?.error || ACTION_ERROR),
                confirmationNeeded: result?.code === CONFIRMATION_REQUIRED
            })
        };
    } catch (e) {
        console.error('Failed to update the email:', e);
        return { failure: fail(500, { emailError: ACTION_ERROR, confirmationNeeded: false }) };
    }
}

/** Modifie la passkey désignée par `passkey_id` et retourne de quoi afficher un échec. */
async function callPasskeyApi(fetch: typeof globalThis.fetch, method: string, data: FormData, body: unknown) {
    const id = Number(data.get('passkey_id'));
    if (!Number.isInteger(id) || id <= 0) return fail(400, { passkeyError: 'Passkey invalide.' });
    try {
        const response = await fetch(`/api/user/passkeys/${id}`, {
            method,
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(body)
        });
        if (response.ok) return null;
        const result = await response.json().catch(() => null);
        // Déjà supprimée (autre onglet, par exemple) : le résultat voulu est atteint.
        if (method === 'DELETE' && result?.code === 'NOT_FOUND') return null;
        return fail(response.status, { passkeyError: String(result?.error || ACTION_ERROR) });
    } catch (e) {
        console.error('Failed to update a passkey:', e);
        return fail(500, { passkeyError: ACTION_ERROR });
    }
}

const ACTION_ERROR = "L'opération a échoué. Réessayez plus tard.";

/**
 * La demande est enregistrée même si l'envoi a échoué : la page propose alors de renvoyer.
 * `sent` est aussi vrai quand l'adresse a déjà reçu trop d'emails, sans que l'API le dise.
 */
function emailRequested(result: { sent?: boolean } | null) {
    return result?.sent
        ? {
              emailMessage:
                  "Email envoyé. Ouvrez le lien reçu pour confirmer votre adresse. Si rien n'arrive d'ici " +
                  "quelques minutes, vérifiez l'adresse et vos spams, puis réessayez demain : une même " +
                  "adresse ne reçoit que quelques emails par jour."
          }
        : { emailError: "L'email n'a pas pu être envoyé. Vérifiez l'adresse, puis renvoyez-le." };
}

export const load: PageServerLoad = async ({ fetch, url, locals, cookies }) => {
    // Une navigation côté client ne relance pas le layout, qui fait le même contrôle.
    if (!locals.user) throw redirect(303, '/login');

    // Le backend n'envoie `has_email` que si l'envoi d'emails est activé.
    const emailEnabled = locals.user.has_email !== undefined;
    const [apiTokens, loginMethods, emailStatus, passkeys] = await withCurrentSession({ fetch, url }, (fetch) =>
        Promise.all([
            loadOrNull<ApiToken[]>(fetch, '/api/user/api-tokens'),
            loadOrNull<LoginMethods>(fetch, '/api/user/identities'),
            emailEnabled ? loadOrNull<EmailStatus>(fetch, '/api/user/email') : null,
            loadPasskeys(fetch)
        ])
    );
    return {
        apiTokens,
        loginMethods,
        emailStatus,
        emailEnabled,
        googleEnabled: isGoogleEnabled(),
        // L'action seulement : le token reste côté serveur.
        confirmedAction: googleConfirmation.get(cookies)?.action ?? null,
        passkeyEnabled: passkeys.enabled,
        passkeys: passkeys.list
    };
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

    // Compte créé avec Google, qui vient de le confirmer. Le backend refuse si un mot de passe existe déjà.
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
            body: JSON.stringify({
                new_password: newPassword,
                refresh_token: cookies.get('refresh_token'),
                ...confirmationFor(cookies, 'password')
            })
        });

        if (!response.ok) {
            const result = await response.json().catch(() => null);
            forgetUsedConfirmation(cookies, 'password', { ok: false, code: result?.code });
            if (result?.code === 'WRONG_CURRENT_PASSWORD') {
                return fail(409, { error: 'Votre compte a déjà un mot de passe. Rechargez la page.' });
            }
            return fail(response.status, {
                error: result?.error || 'Une erreur est survenue.',
                confirmationNeeded: result?.code === CONFIRMATION_REQUIRED
            });
        }

        forgetUsedConfirmation(cookies, 'password', { ok: true });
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

    renamePasskey: async ({ request, fetch }) => {
        const data = await request.formData();
        const failure = await callPasskeyApi(fetch, 'PATCH', data, { name: String(data.get('name') ?? '') });
        return failure ?? { passkeyMessage: 'La passkey est renommée.' };
    },

    deletePasskey: async ({ request, fetch }) => {
        const data = await request.formData();
        const failure = await callPasskeyApi(fetch, 'DELETE', data, {
            current_password: data.get('current_password') ?? ''
        });
        return (
            failure ?? {
                passkeyMessage:
                    'La passkey est supprimée de Setly. Les appareils déjà connectés le restent. Vous pouvez aussi la retirer de votre appareil, dans ses réglages de mots de passe.'
            }
        );
    },

    saveEmail: async ({ request, fetch, cookies }) => {
        const data = await request.formData();
        const email = String(data.get('email') ?? '').trim();
        const validation = validateEmail(email);
        if (!validation.success) return fail(400, { emailError: validation.error });

        const { failure, result } = await callEmailApi(fetch, {
            path: '/api/user/email',
            method: 'PUT',
            body: {
                email,
                current_password: data.get('current_password') ?? '',
                ...confirmationFor(cookies, 'email')
            }
        });
        forgetUsedConfirmation(cookies, 'email', {
            ok: !failure,
            code: failure?.data.confirmationNeeded ? CONFIRMATION_REQUIRED : undefined
        });
        return failure ?? emailRequested(result);
    },

    resendEmail: async ({ fetch }) => {
        const { failure, result } = await callEmailApi(fetch, { path: '/api/user/email/resend', method: 'POST' });
        return failure ?? emailRequested(result);
    },

    removeEmail: async ({ request, fetch }) => {
        const data = await request.formData();
        const { failure } = await callEmailApi(fetch, {
            path: '/api/user/email',
            method: 'DELETE',
            body: { current_password: data.get('current_password') ?? '' }
        });
        return failure ?? { emailMessage: 'Votre adresse email a été retirée.' };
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
