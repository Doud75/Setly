import type { Cookies } from '@sveltejs/kit';

/** Cookie `httpOnly` limité à `path`, qui garde une valeur d'une étape à la suivante. */
export function jsonCookie<T>(name: string, path: string, maxAge: number) {
	return {
		set(cookies: Cookies, value: T) {
			cookies.set(name, JSON.stringify(value), {
				path,
				httpOnly: true,
				secure: process.env.NODE_ENV === 'production',
				sameSite: 'lax',
				maxAge
			});
		},
		get(cookies: Cookies): T | null {
			try {
				return JSON.parse(cookies.get(name) ?? 'null');
			} catch {
				return null;
			}
		},
		delete(cookies: Cookies) {
			cookies.delete(name, { path });
		}
	};
}
