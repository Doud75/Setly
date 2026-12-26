import { error, redirect } from '@sveltejs/kit';
import { isConfirmedAction, type ConfirmedAction } from '$lib/confirmedAction';
import {
	confirmationPage,
	googleFailure,
	isGoogleEnabled,
	pendingGoogle,
	withGoogleResult,
	type GoogleMode
} from '$lib/server/google';
import { safeRedirect } from '$lib/server/redirect';
import type { RequestHandler } from './$types';

type FetchStart = (path: string, body?: unknown) => Promise<Response>;

function requestStart(fetchStart: FetchStart, mode: GoogleMode, action: ConfirmedAction | undefined, data: FormData) {
	switch (mode) {
		case 'confirm':
			return fetchStart('/api/user/identities/google/confirm/start', { action });
		case 'link':
			return fetchStart('/api/user/identities/google/start', {
				current_password: data.get('current_password') ?? ''
			});
		default:
			return fetchStart('/api/auth/google/start');
	}
}

// En POST : SvelteKit refuse les formulaires d'un autre site, qui ne peut donc pas
// faire démarrer une liaison ou une confirmation à l'insu de l'utilisateur.
export const POST: RequestHandler = async ({ request, cookies, fetch, locals }) => {
	if (!isGoogleEnabled()) throw error(404, 'Page introuvable.');

	const data = await request.formData();
	const requested = data.get('mode');
	const mode: GoogleMode = requested === 'link' || requested === 'confirm' ? requested : 'login';
	const requestedAction = data.get('action');
	const action = mode === 'confirm' && isConfirmedAction(requestedAction) ? requestedAction : undefined;
	if (mode === 'confirm' && !action) throw error(400, 'Action inconnue.');
	const from = mode === 'login' ? safeRedirect(data.get('from'), '/login') : '/settings/account';
	const redirectTo = safeRedirect(data.get('redirectTo'));

	if (mode !== 'login' && !locals.user) throw redirect(303, withGoogleResult('/login', 'session'));

	const fetchStart: FetchStart = (path, body) =>
		fetch(path, {
			method: 'POST',
			...(body !== undefined && {
				headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(body)
			})
		});
	const response = await requestStart(fetchStart, mode, action, data);
	if (!response.ok) {
		const result = await googleFailure(response);
		if (action && result !== 'session') throw redirect(303, confirmationPage(action, result));
		const page = result === 'session' ? '/login' : from;
		throw redirect(303, withGoogleResult(page, result, redirectTo));
	}

	const { authorization_url, state } = await response.json();
	pendingGoogle.set(cookies, { state, mode, action, from, redirectTo });
	throw redirect(303, authorization_url);
};
