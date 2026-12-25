const MESSAGES = {
	denied: 'Connexion avec Google annulée.',
	state: 'Cette tentative de connexion avec Google a expiré. Réessayez.',
	failed: 'La connexion avec Google a échoué. Réessayez.',
	unavailable: 'La connexion avec Google est momentanément indisponible. Réessayez plus tard.',
	rate: 'Trop de tentatives. Réessayez plus tard.',
	expired: 'Votre inscription a expiré. Reconnectez-vous avec Google.',
	exists: 'Un compte Setly existe déjà pour ce compte Google. Connectez-vous avec Google.',
	session: "Votre session a expiré : Google n'a pas été lié. Reconnectez-vous.",
	account: "Google n'a pas été lié : la demande venait d'un autre compte.",
	password: "Le mot de passe actuel est incorrect : Google n'a pas été lié.",
	taken: 'Ce compte Google est déjà lié à un autre compte Setly.',
	already: 'Un compte Google est déjà lié à votre compte.',
	linked: 'Votre compte Google est lié.'
};

/** Résultat d'un passage par Google, transmis à la page suivante dans `?google=`. */
export type GoogleResult = keyof typeof MESSAGES;

export function googleMessage(url: URL): string | null {
	const result = url.searchParams.get('google');
	return result && Object.hasOwn(MESSAGES, result) ? MESSAGES[result as GoogleResult] : null;
}
