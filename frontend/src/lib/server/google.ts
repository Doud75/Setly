import { env } from '$env/dynamic/private';
import type { Cookies } from '@sveltejs/kit';
import type { GoogleResult } from '$lib/googleMessages';

// Volontairement plus long que les 10 minutes côté serveur, seules à compter pour la
// sécurité : après une expiration, on sait encore où renvoyer l'utilisateur.
const MAX_AGE = 60 * 60;

export type GoogleMode = 'login' | 'link';

/** Passage par Google en cours. Lié au navigateur par un cookie `httpOnly`. */
export type PendingGoogle = {
	state: string;
	mode: GoogleMode;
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

function jsonCookie<T>(name: string, path: string) {
	return {
		set(cookies: Cookies, value: T) {
			cookies.set(name, JSON.stringify(value), {
				path,
				httpOnly: true,
				secure: process.env.NODE_ENV === 'production',
				sameSite: 'lax',
				maxAge: MAX_AGE
			});
		},
		get(cookies: Cookies): T | null {
			try {
				return JSON.parse(cookies.get(name) ?? 'null');
			} catch {
				return null;
			}
		},
		delete(cookies: Cookies) {
			cookies.delete(name, { path });
		}
	};
}

export const pendingGoogle = jsonCookie<PendingGoogle>('google_oauth', '/auth/google');
export const pendingSignup = jsonCookie<PendingSignup>('google_signup', '/signup/google');

export function withGoogleResult(path: string, result: GoogleResult, redirectTo = '/'): string {
	const params = new URLSearchParams({ google: result });
	if (redirectTo !== '/' && (path === '/login' || path === '/signup')) {
		params.set('redirectTo', redirectTo);
	}
	return `${path}?${params}`;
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
		case 'FORBIDDEN':
			return 'account';
		case 'UNAUTHORIZED':
		case 'SESSION_OUTDATED':
			return 'session';
		default:
			return 'unavailable';
	}
}
