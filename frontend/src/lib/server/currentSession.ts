import { redirect, type RequestEvent } from '@sveltejs/kit';

/**
 * Le backend refuse, sur les routes de compte et de groupe, un JWT émis avant le dernier
 * changement de mot de passe.
 */
export async function isSessionOutdated(response: Response): Promise<boolean> {
	if (response.status !== 401) return false;
	const body = await response
		.clone()
		.json()
		.catch(() => null);
	return body?.code === 'SESSION_OUTDATED';
}

/**
 * Exécute `run` et recharge la page si le backend a refusé le JWT. Le proxy `/api/*` a alors
 * retiré le cookie `jwt_token` : au rechargement, `hooks.server.ts` renouvelle la session, ou
 * l'utilisateur arrive sur la page de connexion. Ce que `run` a retourné ou levé est ignoré,
 * même s'il a intercepté l'erreur.
 */
export async function withCurrentSession<R>(
	event: { fetch: typeof fetch; url: URL },
	run: (fetch: typeof globalThis.fetch) => R
): Promise<Awaited<R>> {
	let outdated = false;
	const checkedFetch: typeof fetch = async (input, init) => {
		const response = await event.fetch(input, init);
		if (await isSessionOutdated(response)) outdated = true;
		return response;
	};

	try {
		const result = await run(checkedFetch);
		if (!outdated) return result;
	} catch (thrown) {
		if (!outdated) throw thrown;
	}
	throw redirect(303, event.url.pathname);
}

/** Applique `withCurrentSession` à toutes les actions d'une page. */
export function requireCurrentSession<
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	T extends Record<string, (event: RequestEvent<any, any>) => unknown>
>(actions: T): T {
	return Object.fromEntries(
		Object.entries(actions).map(([name, action]) => [
			name,
			(event: RequestEvent) =>
				withCurrentSession(event, (fetch) => action({ ...event, fetch }))
		])
	) as T;
}
