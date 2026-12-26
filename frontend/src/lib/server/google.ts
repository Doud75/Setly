import { env } from '$env/dynamic/private';
import { CONFIRMED_ACTIONS, type ConfirmedAction } from '$lib/confirmedAction';
import type { GoogleResult } from '$lib/googleMessages';
import { jsonCookie } from '$lib/server/jsonCookie';

// Volontairement plus long que les 10 minutes côté serveur, seules à compter pour la
// sécurité : après une expiration, on sait encore où renvoyer l'utilisateur.
const MAX_AGE = 60 * 60;

export type GoogleMode = 'login' | 'link' | 'confirm';

/** Passage par Google en cours. Lié au navigateur par un cookie `httpOnly`. */
export type PendingGoogle = {
	state: string;
	mode: GoogleMode;
	/** Action à confirmer, avec le mode `confirm`. */
	action?: ConfirmedAction;
	/** Page de départ, où revenir en cas de refus. */
	from: string;
	redirectTo: string;
};

/** Inscription qui attend le choix du nom d'utilisateur. */
export type PendingSignup = {
	token: string;
	suggestedUsername: string;
	redirectTo: string;
};

/** Même règle que le backend (`Config.GoogleEnabled`) : les deux lisent le même `.env`. */
export function isGoogleEnabled(): boolean {
	return Boolean(env.GOOGLE_CLIENT_ID && env.GOOGLE_CLIENT_SECRET && env.GOOGLE_REDIRECT_URL);
}

export const pendingGoogle = jsonCookie<PendingGoogle>('google_oauth', '/auth/google', MAX_AGE);
export const pendingSignup = jsonCookie<PendingSignup>(
	'google_signup',
	'/signup/google',
	MAX_AGE
);

export function withGoogleResult(path: string, result: GoogleResult, redirectTo = '/'): string {
	const params = new URLSearchParams({ google: result });
	if (redirectTo !== '/' && (path === '/login' || path === '/signup')) {
		params.set('redirectTo', redirectTo);
	}
	return `${path}?${params}`;
}

/** Section du compte où l'action se fait. `result` est absent quand la confirmation a réussi. */
export function confirmationPage(action: ConfirmedAction, result?: GoogleResult): string {
	const query = result ? `?${new URLSearchParams({ google: result, action })}` : '';
	return `/settings/account${query}#${CONFIRMED_ACTIONS[action]}`;
}

/** Traduit une réponse d'erreur du backend. Tout ce qui n'est pas prévu est une panne. */
export async function googleFailure(response: Response): Promise<GoogleResult> {
	const code = (await response.json().catch(() => null))?.code;
	switch (code) {
		case 'INVALID_OAUTH_STATE':
			return 'state';
		case 'GOOGLE_AUTH_FAILED':
			return 'failed';
		case 'RATE_LIMITED':
			return 'rate';
		case 'INVALID_SIGNUP_TOKEN':
			return 'expired';
		case 'WRONG_CURRENT_PASSWORD':
			return 'password';
		case 'IDENTITY_TAKEN':
			return 'taken';
		case 'PROVIDER_ALREADY_LINKED':
			return 'already';
		case 'OTHER_GOOGLE_ACCOUNT':
			return 'other';
		case 'FORBIDDEN':
			return 'account';
		case 'UNAUTHORIZED':
		case 'SESSION_OUTDATED':
			return 'session';
		default:
			return 'unavailable';
	}
}
