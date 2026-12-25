import { error, redirect } from '@sveltejs/kit';
import {
	googleFailure,
	isGoogleEnabled,
	pendingGoogle,
	withGoogleResult,
	type GoogleMode
} from '$lib/server/google';
import { safeRedirect } from '$lib/server/redirect';
import type { RequestHandler } from './$types';

// En POST : SvelteKit refuse les formulaires d'un autre site, qui ne peut donc pas
// faire démarrer une liaison à l'insu de l'utilisateur.
export const POST: RequestHandler = async ({ request, cookies, fetch, locals }) => {
	if (!isGoogleEnabled()) throw error(404, 'Page introuvable.');

	const data = await request.formData();
	const mode: GoogleMode = data.get('mode') === 'link' ? 'link' : 'login';
	const from = mode === 'link' ? '/settings/account' : safeRedirect(data.get('from'), '/login');
	const redirectTo = safeRedirect(data.get('redirectTo'));

	if (mode === 'link' && !locals.user) throw redirect(303, withGoogleResult('/login', 'session'));

	const response =
		mode === 'link'
			? await fetch('/api/user/identities/google/start', {
					method: 'POST',
					headers: { 'Content-Type': 'application/json' },
					body: JSON.stringify({ current_password: data.get('current_password') ?? '' })
				})
			: await fetch('/api/auth/google/start', { method: 'POST' });
	if (!response.ok) {
		const result = await googleFailure(response);
		const page = result === 'session' ? '/login' : from;
		throw redirect(303, withGoogleResult(page, result, redirectTo));
	}

	const { authorization_url, state } = await response.json();
	pendingGoogle.set(cookies, { state, mode, from, redirectTo });
	throw redirect(303, authorization_url);
};
