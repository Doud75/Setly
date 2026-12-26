import { error } from '@sveltejs/kit';
import { env } from '$env/dynamic/private';
import { isSessionOutdated } from '$lib/server/currentSession';
import type { RequestHandler } from './$types';

const BACKEND_URL = env.BACKEND_INTERNAL_URL || 'http://backend:8089/api';

// Leurs réponses portent un `state`, un token à usage unique ou une session : seules nos
// routes serveur les appellent, elles gardent ces valeurs dans des cookies `httpOnly`.
const SERVER_ONLY = /\/((auth|user\/identities)\/google|auth\/(passkey|password)|user\/(password|passkeys))(\/|$)/;

/**
 * Construit l'URL du backend, ou retourne null si le chemin est refusé. Le contrôle
 * porte sur le chemin que le backend verra, pas sur `slug` : `fetch` résout les `..`,
 * et le routeur Go décode chaque segment et fusionne les `/` répétés.
 */
function backendUrl(slug: string, search: string, isSubRequest: boolean): URL | null {
	try {
		const segments = decodeURIComponent(slug).split('/');
		if (segments.some((s) => s === '.' || s === '..' || s.includes('\\'))) return null;

		const url = new URL(`${BACKEND_URL}/${slug}${search}`);
		const path = decodeURIComponent(url.pathname).replace(/\/+/g, '/');
		return !isSubRequest && SERVER_ONLY.test(path) ? null : url;
	} catch {
		return null; // encodage invalide
	}
}

const handleProxy: RequestHandler = async ({
	request,
	params,
	locals,
	cookies,
	getClientAddress,
	isSubRequest
}) => {
	const proxyUrl = backendUrl(params.slug, new URL(request.url).search, isSubRequest);
	if (!proxyUrl) throw error(404, 'Not found');

	const headers = new Headers(request.headers);

	if (locals.token) {
		headers.set('Authorization', `Bearer ${locals.token}`);
	}

	if (locals.activeBandId) {
		headers.set('X-Band-ID', locals.activeBandId);
	}

	try {
		headers.set('X-Forwarded-For', getClientAddress());
	} catch {
		// Ignore if getClientAddress is not available (e.g. during prerendering)
	}

	try {
		const res = await globalThis.fetch(proxyUrl, {
			method: request.method,
			headers: headers,
			body: request.method !== 'GET' && request.method !== 'HEAD' ? request.body : null,
			duplex: 'half'
		});

		// La prochaine requête renouvellera la session avec le refresh token, s'il est encore
		// accepté, au lieu de représenter ce JWT jusqu'à son expiration.
		if (locals.token && (await isSessionOutdated(res))) {
			cookies.delete('jwt_token', { path: '/' });
		}

		// Recopie dans une Response à headers mutables : la Response brute de fetch()
		// a des Headers immuables, et SvelteKit doit pouvoir y attacher les Set-Cookie
		// posés lors d'un refresh de token (sinon TypeError: immutable -> 500).
		const responseHeaders = new Headers(res.headers);
		responseHeaders.delete('content-encoding'); // body déjà décodé par fetch
		responseHeaders.delete('content-length'); // longueur invalide après recopie

		return new Response(res.body, {
			status: res.status,
			statusText: res.statusText,
			headers: responseHeaders
		});
	} catch (e) {
		console.error('API proxy error:', e);
		throw error(500, 'Could not connect to the backend API.');
	}
};

export const GET = handleProxy;
export const POST = handleProxy;
export const PUT = handleProxy;
export const PATCH = handleProxy;
export const DELETE = handleProxy;
