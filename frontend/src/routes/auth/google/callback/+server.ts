import { error, redirect } from '@sveltejs/kit';
import {
	confirmationPage,
	googleFailure,
	isGoogleEnabled,
	pendingGoogle,
	pendingSignup,
	withGoogleResult,
	type GoogleMode
} from '$lib/server/google';
import type { GoogleResult } from '$lib/googleMessages';
import { googleConfirmation } from '$lib/server/googleConfirmation';
import { safeRedirect } from '$lib/server/redirect';
import { setSessionCookies } from '$lib/server/session';
import type { RequestHandler } from './$types';

const BACKEND_PATHS: Record<GoogleMode, string> = {
	login: '/api/auth/google/callback',
	link: '/api/user/identities/google',
	confirm: '/api/user/identities/google/confirm'
};

export const GET: RequestHandler = async ({ url, cookies, fetch, locals }) => {
	if (!isGoogleEnabled()) throw error(404, 'Page introuvable.');

	const pending = pendingGoogle.get(cookies);
	pendingGoogle.delete(cookies);

	const state = url.searchParams.get('state');
	const redirectTo = safeRedirect(pending?.redirectTo);
	const mode = pending?.mode ?? 'login';
	const action = mode === 'confirm' ? pending?.action : undefined;
	const errorPage = mode !== 'login' && locals.user ? '/settings/account' : '/login';
	const failurePage = (result: GoogleResult, page = errorPage) =>
		action && page !== '/login'
			? confirmationPage(action, result)
			: withGoogleResult(page, result, redirectTo);

	// Sans cette comparaison, un attaquant pourrait faire ouvrir à sa victime un retour
	// Google qu'il a lui-même préparé, et la connecter à son propre compte.
	if (!pending || !state || state !== pending.state) {
		throw redirect(303, failurePage('state'));
	}

	if (url.searchParams.has('error')) {
		const result = url.searchParams.get('error') === 'access_denied' ? 'denied' : 'failed';
		throw redirect(303, failurePage(result, safeRedirect(pending.from, '/login')));
	}

	const response = await fetch(BACKEND_PATHS[mode], {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ code: url.searchParams.get('code') ?? '', state })
	});

	if (!response.ok) {
		const result = await googleFailure(response);
		throw redirect(303, failurePage(result, result === 'session' ? '/login' : errorPage));
	}

	if (mode === 'link') throw redirect(303, withGoogleResult('/settings/account', 'linked'));

	const result = await response.json();
	if (action) {
		googleConfirmation.set(cookies, { action, token: result.confirmation_token });
		throw redirect(303, confirmationPage(action));
	}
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
