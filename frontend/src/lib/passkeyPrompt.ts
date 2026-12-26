import { platformAuthenticatorIsAvailable } from '@simplewebauthn/browser';

const PENDING = 'passkey_prompt_pending';
const DONE = 'passkey_prompt_done';

/** À appeler après une connexion par mot de passe : la page suivante peut proposer une passkey. */
export function requestPasskeyPrompt(): void {
	try {
		if (!localStorage.getItem(DONE)) sessionStorage.setItem(PENDING, '1');
	} catch {
		// Stockage refusé : la proposition reviendrait à chaque connexion, on n'en fait aucune.
	}
}

/** La proposition ne reviendra plus sur cet appareil : déjà faite, ou devenue inutile. */
export function endPasskeyPrompt(): void {
	try {
		sessionStorage.removeItem(PENDING);
		localStorage.setItem(DONE, '1');
	} catch {
		// Rien n'a pu être demandé non plus.
	}
}

export function isPasskeyPromptPending(): boolean {
	try {
		return sessionStorage.getItem(PENDING) !== null;
	} catch {
		return false;
	}
}

/** Indique s'il faut proposer une passkey maintenant. La réponse n'est vraie qu'une fois. */
export async function takePasskeyPrompt(): Promise<boolean> {
	if (!isPasskeyPromptPending()) return false;
	sessionStorage.removeItem(PENDING);
	if (!(await platformAuthenticatorIsAvailable().catch(() => false))) return false;
	endPasskeyPrompt();
	return true;
}
