import type { Cookies } from '@sveltejs/kit';
import { SESSION_COOKIE_MAX_AGE } from '$lib/server/session';

/** Liste d'invitations en attente. Un échec est journalisé sans bloquer le reste de la page. */
export async function loadInvitations<T>(fetch: typeof globalThis.fetch, path: string): Promise<T[]> {
	try {
		const response = await fetch(path);
		if (response.ok) return (await response.json()) as T[];
		console.error(`Failed to load ${path}: status ${response.status}`);
	} catch (e) {
		console.error(`Failed to load ${path}:`, e);
	}
	return [];
}

/** Ajoute le groupe rejoint aux cookies et l'active, comme après un lien d'invitation. */
export function activateJoinedBand(cookies: Cookies, band: { id: number; name: string }) {
	const options = {
		path: '/',
		httpOnly: true,
		secure: process.env.NODE_ENV === 'production',
		maxAge: SESSION_COOKIE_MAX_AGE,
		sameSite: 'lax' as const
	};
	const userBands: { id: number; name: string }[] = JSON.parse(cookies.get('user_bands') ?? '[]');

	cookies.set('active_band_id', band.id.toString(), options);
	if (!userBands.some((b) => b.id === band.id)) {
		cookies.set('user_bands', JSON.stringify([...userBands, band]), options);
	}
}
