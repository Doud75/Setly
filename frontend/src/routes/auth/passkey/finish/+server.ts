import { json } from '@sveltejs/kit';
import { finishPasskey, passkeyFailure, readBody } from '$lib/server/passkey';
import { safeRedirect } from '$lib/server/redirect';
import { setSessionCookies } from '$lib/server/session';
import type { RequestHandler } from './$types';

export const POST: RequestHandler = async (event) => {
	const { credential, redirectTo } = await readBody(event.request);
	const response = await finishPasskey(event, 'login', credential);
	if (!response.ok) return passkeyFailure(response);

	setSessionCookies(event.cookies, await response.json());
	return json({ redirectTo: safeRedirect(redirectTo) });
};
