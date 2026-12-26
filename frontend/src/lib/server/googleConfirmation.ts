import type { Cookies } from '@sveltejs/kit';
import type { ConfirmedAction } from '$lib/confirmedAction';
import { jsonCookie } from '$lib/server/jsonCookie';

/** Même code que le backend : absente, expirée ou déjà utilisée. */
export const CONFIRMATION_REQUIRED = 'GOOGLE_CONFIRMATION_REQUIRED';

/**
 * Confirmation obtenue, valable 10 minutes comme côté serveur. Lue par la page du compte et
 * par `/auth/passkey` : d'où le chemin `/`. La page n'en connaît que l'action.
 */
export const googleConfirmation = jsonCookie<{ action: ConfirmedAction; token: string }>(
	'google_confirmation',
	'/',
	10 * 60
);

/** Champ à joindre à la requête, vide si la confirmation concerne une autre action. */
export function confirmationFor(cookies: Cookies, action: ConfirmedAction): { google_confirmation?: string } {
	const confirmation = googleConfirmation.get(cookies);
	return confirmation?.action === action ? { google_confirmation: confirmation.token } : {};
}

/** Oublie une confirmation que le backend a consommée ou refusée. */
export function forgetUsedConfirmation(
	cookies: Cookies,
	action: ConfirmedAction,
	outcome: { ok: boolean; code?: string }
): void {
	if (!outcome.ok && outcome.code !== CONFIRMATION_REQUIRED) return;
	if (googleConfirmation.get(cookies)?.action === action) googleConfirmation.delete(cookies);
}
