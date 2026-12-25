import type { Cookies } from '@sveltejs/kit';

// Aligné sur RefreshTokenDuration (backend/auth/jwt.go) : 180 jours, en secondes.
export const SESSION_COOKIE_MAX_AGE = 60 * 60 * 24 * 180;

/** Réponse `AuthResponse` du backend, identique pour tous les moyens de connexion. */
export type SessionResponse = {
	token: string;
	refresh_token: string;
	bands?: { id: number }[];
	default_band_id?: number | null;
};

/** Remplace la session du navigateur par celle que le backend vient d'ouvrir. */
export function setSessionCookies(cookies: Cookies, session: SessionResponse) {
	const options = {
		path: '/',
		httpOnly: true,
		secure: process.env.NODE_ENV === 'production',
		maxAge: SESSION_COOKIE_MAX_AGE,
		sameSite: 'lax' as const
	};

	for (const name of ['jwt_token', 'refresh_token', 'user_bands', 'active_band_id']) {
		cookies.delete(name, { path: '/' });
	}

	cookies.set('jwt_token', session.token, options);
	if (session.refresh_token) {
		cookies.set('refresh_token', session.refresh_token, options);
	}
	if (session.bands && session.bands.length > 0) {
		const activeBandId = session.default_band_id ?? session.bands[0].id;
		cookies.set('user_bands', JSON.stringify(session.bands), options);
		cookies.set('active_band_id', activeBandId.toString(), options);
	}
}
