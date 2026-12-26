import { isFeatureEnabled } from '$lib/server/features';

/** Pour un utilisateur connecté, `locals.user.has_email` le dit déjà, sans requête. */
export function isEmailEnabled(fetch: typeof globalThis.fetch): Promise<boolean | null> {
	return isFeatureEnabled(fetch, 'email');
}
