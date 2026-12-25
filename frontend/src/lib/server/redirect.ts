const BASE = 'http://interne.invalid';

/**
 * Retourne `target` s'il désigne une page de l'application, sinon `fallback`.
 * L'URL est analysée comme le ferait un navigateur : `//hote`, `/\hote` ou
 * `/<tabulation>/hote` commencent par `/` mais mènent à un autre site.
 */
export function safeRedirect(target: unknown, fallback = '/'): string {
	if (typeof target !== 'string' || !target.startsWith('/')) return fallback;
	try {
		const url = new URL(target, BASE);
		// `/..//hote` reste sur le site, mais sa forme normalisée est `//hote`.
		if (url.origin !== BASE || url.pathname.startsWith('//')) return fallback;
		return url.pathname + url.search + url.hash;
	} catch {
		return fallback;
	}
}
