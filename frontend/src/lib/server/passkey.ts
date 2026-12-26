import { json, type RequestEvent } from '@sveltejs/kit';
import { jsonCookie } from '$lib/server/jsonCookie';

// Plus long que les 5 minutes côté serveur, seules à compter pour la sécurité.
const MAX_AGE = 10 * 60;

const STEPS = {
	login: {
		path: '/api/auth/passkey',
		cookie: jsonCookie<string>('passkey_login', '/auth/passkey', MAX_AGE)
	},
	register: {
		path: '/api/user/passkeys/register',
		cookie: jsonCookie<string>('passkey_register', '/auth/passkey', MAX_AGE)
	}
};

export type PasskeyStep = keyof typeof STEPS;

/** Retourne le refus du backend au navigateur. Tout ce qui n'est pas prévu est une panne. */
export async function passkeyFailure(response: Response): Promise<Response> {
	const body = await response.json().catch(() => null);
	return json(
		{ error: body?.error, code: body?.code },
		{ status: response.status >= 400 ? response.status : 502 }
	);
}

/**
 * Demande un challenge. Son token reste dans un cookie que la page ne peut pas lire : un
 * autre navigateur ne peut pas terminer l'opération.
 */
export async function beginPasskey(
	{ fetch, cookies }: Pick<RequestEvent, 'fetch' | 'cookies'>,
	step: PasskeyStep,
	body: Record<string, unknown> = {}
): Promise<Response> {
	const { path, cookie } = STEPS[step];
	const response = await fetch(`${path}/begin`, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(body)
	});
	if (!response.ok) return passkeyFailure(response);

	const { token, options } = await response.json();
	cookie.set(cookies, token);
	return json({ options });
}

/** Envoie la réponse de l'appareil au backend, avec le token du cookie, qui ne sert qu'une fois. */
export async function finishPasskey(
	{ fetch, cookies }: Pick<RequestEvent, 'fetch' | 'cookies'>,
	step: PasskeyStep,
	credential: unknown
): Promise<Response> {
	const { path, cookie } = STEPS[step];
	const token = cookie.get(cookies) ?? '';
	cookie.delete(cookies);
	return fetch(`${path}/finish`, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify({ token, credential })
	});
}

/** Corps JSON de la requête, ou un objet vide s'il est illisible. */
export async function readBody(request: Request): Promise<Record<string, unknown>> {
	const body = await request.json().catch(() => null);
	return body && typeof body === 'object' ? body : {};
}
