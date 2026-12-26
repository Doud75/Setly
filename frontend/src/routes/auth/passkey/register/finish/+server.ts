import { json } from '@sveltejs/kit';
import { finishPasskey, passkeyFailure, readBody } from '$lib/server/passkey';
import type { RequestHandler } from './$types';

export const POST: RequestHandler = async (event) => {
	const { credential } = await readBody(event.request);
	const response = await finishPasskey(event, 'register', credential);
	if (!response.ok) return passkeyFailure(response);
	return json(await response.json(), { status: 201 });
};
