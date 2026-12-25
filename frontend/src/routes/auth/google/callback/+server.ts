import { error, redirect } from '@sveltejs/kit';
import {
	googleFailure,
	isGoogleEnabled,
	pendingGoogle,
	pendingSignup,
	withGoogleResult
} from '$lib/server/google';
import { safeRedirect } from '$lib/server/redirect';
import { setSessionCookies } from '$lib/server/session';
import type { RequestHandler } from './$types';

export const GET: RequestHandler = async ({ url, cookies, fetch, locals }) => {
	if (!isGoogleEnabled()) throw error(404, 'Page introuvable.');

	const pending = pendingGoogle.get(cookies);
	pendingGoogle.delete(cookies);

	const state = url.searchParams.get('state');
	const redirectTo = safeRedirect(pending?.redirectTo);
	const isLink = pending?.mode === 'link';
	const errorPage = isLink && locals.user ? '/settings/account' : '/login';

	// Sans cette comparaison, un attaquant pourrait faire ouvrir à sa victime un retour
	// Google qu'il a lui-même préparé, et la connecter à son propre compte.
	if (!pending || !state || state !== pending.state) {
		throw redirect(303, withGoogleResult(errorPage, 'state', redirectTo));
	}

	if (url.searchParams.has('error')) {
		const result = url.searchParams.get('error') === 'access_denied' ? 'denied' : 'failed';
		throw redirect(303, withGoogleResult(safeRedirect(pending.from, '/login'), result, redirectTo));
	}

	const response = await fetch(
		isLink ? '/api/user/identities/google' : '/api/auth/google/callback',
		{
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ code: url.searchParams.get('code') ?? '', state })
		}
	);

	if (!response.ok) {
		const result = await googleFailure(response);
		const page = result === 'session' ? '/login' : errorPage;
		throw redirect(303, withGoogleResult(page, result, redirectTo));
	}

	if (isLink) throw redirect(303, withGoogleResult('/settings/account', 'linked'));

	const result = await response.json();
	if (result.signup_required) {
		pendingSignup.set(cookies, {
			token: result.signup_token,
			suggestedUsername: result.suggested_username,
			redirectTo
		});
		throw redirect(303, '/signup/google');
	}

	setSessionCookies(cookies, result);
	throw redirect(303, redirectTo);
};
