/**
 * Indique si le backend a réellement activé l'envoi d'emails, ou null s'il ne répond pas.
 * Les variables ne suffisent pas : une configuration remplie peut être invalide. Pour un
 * utilisateur connecté, `locals.user.has_email` le dit déjà, sans requête.
 */
export async function isEmailEnabled(fetch: typeof globalThis.fetch): Promise<boolean | null> {
	try {
		const response = await fetch('/api/features', { signal: AbortSignal.timeout(1500) });
		return response.ok ? (await response.json()).email === true : null;
	} catch {
		return null;
	}
}
