import { error, fail, redirect } from '@sveltejs/kit';
import { isGoogleEnabled, pendingSignup, withGoogleResult } from '$lib/server/google';
import { safeRedirect } from '$lib/server/redirect';
import { setSessionCookies } from '$lib/server/session';
import { validateUsername } from '$lib/validation';
import type { Actions, PageServerLoad } from './$types';

export const load: PageServerLoad = ({ cookies }) => {
	if (!isGoogleEnabled()) throw error(404, 'Page introuvable.');

	const pending = pendingSignup.get(cookies);
	if (!pending) throw redirect(303, withGoogleResult('/login', 'expired'));

	// Le signup_token reste dans le cookie : il ne doit pas atteindre la page.
	return { suggestedUsername: pending.suggestedUsername };
};

export const actions: Actions = {
	default: async ({ request, cookies, fetch }) => {
		if (!isGoogleEnabled()) throw error(404, 'Page introuvable.');

		const pending = pendingSignup.get(cookies);
		if (!pending) throw redirect(303, withGoogleResult('/login', 'expired'));

		const username = (await request.formData()).get('username')?.toString() ?? '';
		const validation = validateUsername(username);
		if (!validation.success) return fail(400, { username, error: validation.error });

		const response = await fetch('/api/auth/google/complete-signup', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ signup_token: pending.token, username })
		});
		const redirectTo = safeRedirect(pending.redirectTo);

		if (response.ok) {
			setSessionCookies(cookies, await response.json());
			pendingSignup.delete(cookies);
			throw redirect(303, redirectTo);
		}

		const result = await response.json().catch(() => null);
		switch (result?.code) {
			case 'INVALID_SIGNUP_TOKEN':
				pendingSignup.delete(cookies);
				throw redirect(303, withGoogleResult('/login', 'expired', redirectTo));
			case 'IDENTITY_TAKEN':
				pendingSignup.delete(cookies);
				throw redirect(303, withGoogleResult('/login', 'exists', redirectTo));
			case 'RATE_LIMITED':
				return fail(429, {
					username,
					error: 'Trop de tentatives. Patientez un instant avant de réessayer.'
				});
			default:
				return fail(response.status, {
					username,
					error: result?.error ?? 'Impossible de créer le compte. Réessayez plus tard.'
				});
		}
	}
};
