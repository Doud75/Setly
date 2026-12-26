type Features = { email?: boolean; passkey?: boolean };

/**
 * Fonctions facultatives que le backend a réellement activées, ou null s'il ne répond pas.
 * Les variables ne suffisent pas : une configuration remplie peut être invalide.
 */
export async function readFeatures(fetch: typeof globalThis.fetch): Promise<Features | null> {
	try {
		const response = await fetch('/api/features', { signal: AbortSignal.timeout(1500) });
		return response.ok ? await response.json() : null;
	} catch {
		return null;
	}
}

export async function isFeatureEnabled(
	fetch: typeof globalThis.fetch,
	name: keyof Features
): Promise<boolean | null> {
	const features = await readFeatures(fetch);
	return features && features[name] === true;
}
