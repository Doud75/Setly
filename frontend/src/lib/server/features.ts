/**
 * Indique si le backend a réellement activé une fonction facultative, ou null s'il ne répond
 * pas. Les variables ne suffisent pas : une configuration remplie peut être invalide.
 */
export async function isFeatureEnabled(
	fetch: typeof globalThis.fetch,
	name: 'email' | 'passkey'
): Promise<boolean | null> {
	try {
		const response = await fetch('/api/features', { signal: AbortSignal.timeout(1500) });
		return response.ok ? (await response.json())[name] === true : null;
	} catch {
		return null;
	}
}
