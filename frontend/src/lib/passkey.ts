import {
	browserSupportsWebAuthnAutofill,
	startAuthentication,
	startRegistration,
	WebAuthnAbortService,
	WebAuthnError,
	type PublicKeyCredentialRequestOptionsJSON
} from '@simplewebauthn/browser';
import { endPasskeyPrompt } from '$lib/passkeyPrompt';
import type { Passkey } from '$lib/types';

const UNAVAILABLE = 'Les passkeys sont momentanément indisponibles. Réessayez plus tard.';

// Le serveur oublie une demande après 5 minutes : on la renouvelle un peu avant.
const REQUEST_LIFETIME = 4 * 60 * 1000;

/** Refus du serveur, avec un message à montrer. */
export class PasskeyError extends Error {
	constructor(
		message: string,
		readonly code?: string
	) {
		super(message);
	}
}

async function post<T>(path: string, body: unknown): Promise<T> {
	let response: Response;
	try {
		response = await fetch(path, {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify(body)
		});
	} catch {
		throw new PasskeyError('Connexion au serveur impossible. Vérifiez votre réseau.');
	}
	const result = await response.json().catch(() => null);
	if (response.ok && result) return result as T;
	throw new PasskeyError(result?.error || UNAVAILABLE, result?.code);
}

/**
 * Fenêtre fermée, délai dépassé ou aucune passkey choisie. Les navigateurs ne distinguent
 * pas ces cas : ce n'est pas une panne.
 */
export function isCancelled(error: unknown): boolean {
	return error instanceof Error && (error.name === 'NotAllowedError' || error.name === 'AbortError');
}

/** Message d'un échec de connexion qui n'est pas une annulation. */
export function loginErrorMessage(error: unknown): string {
	if (error instanceof PasskeyError) {
		// Le limiteur de débit répond en anglais.
		return error.code === 'RATE_LIMITED'
			? 'Trop de tentatives. Réessayez dans quelques instants.'
			: error.message;
	}
	return 'La connexion par passkey a échoué. Réessayez ou utilisez votre mot de passe.';
}

/** Message d'un échec d'ajout qui n'est pas une annulation. */
export function addErrorMessage(error: unknown): string {
	if (error instanceof PasskeyError) return error.message;
	switch (error instanceof WebAuthnError && error.code) {
		case 'ERROR_AUTHENTICATOR_PREVIOUSLY_REGISTERED':
			return 'Cet appareil a déjà une passkey pour ce compte.';
		case 'ERROR_AUTHENTICATOR_MISSING_DISCOVERABLE_CREDENTIAL_SUPPORT':
		case 'ERROR_AUTHENTICATOR_MISSING_USER_VERIFICATION_SUPPORT':
		case 'ERROR_AUTHENTICATOR_NO_SUPPORTED_PUBKEYCREDPARAMS_ALG':
			return 'Cet appareil ne permet pas de créer cette passkey. Vérifiez que le verrouillage par code, visage ou empreinte est activé.';
		default:
			return "La passkey n'a pas pu être créée. Réessayez.";
	}
}

/** Ajoute une passkey au compte connecté. Le mot de passe est vérifié avant tout. */
export async function addPasskey(name: string, currentPassword: string): Promise<Passkey> {
	const { options } = await post<{ options: Parameters<typeof startRegistration>[0]['optionsJSON'] }>(
		'/auth/passkey/register/begin',
		{ name, current_password: currentPassword }
	);
	const credential = await startRegistration({ optionsJSON: options });
	const passkey = await post<Passkey>('/auth/passkey/register/finish', { credential });
	endPasskeyPrompt();
	return passkey;
}

type LoginHandlers = {
	redirectTo: () => string | undefined;
	/** L'appareil a répondu : le serveur vérifie. */
	onVerifying: () => void;
	onSuccess: (redirectTo: string) => unknown;
	/** Échec après que l'utilisateur a choisi une passkey, ou demandé à s'en servir. */
	onFailure: (error: unknown) => void;
};

/**
 * Connexion par passkey, depuis le bouton ou les suggestions du champ nom d'utilisateur. Une
 * seule demande est en cours à la fois : la plus récente remplace la précédente.
 */
export class PasskeyLogin {
	// Demande du serveur pas encore utilisée. Une demande annulée reste valable.
	#request: { options: PublicKeyCredentialRequestOptionsJSON; expiresAt: number } | null = null;
	#loading: Promise<PublicKeyCredentialRequestOptionsJSON> | null = null;
	#attempt = 0;
	#suggesting = false;
	#renewal: ReturnType<typeof setTimeout> | undefined;

	constructor(private readonly handlers: LoginHandlers) {}

	/** Ouvre la fenêtre du système. */
	async start(): Promise<void> {
		await this.#run(false);
	}

	/**
	 * Propose les passkeys parmi les suggestions du champ, sans rien afficher d'autre. Sans
	 * effet si c'est déjà fait ou si le navigateur ne sait pas le faire.
	 */
	async suggest(): Promise<void> {
		if (this.#suggesting) return;
		this.#suggesting = true;
		const attempt = this.#attempt;
		const supported = await browserSupportsWebAuthnAutofill().catch(() => false);
		if (attempt !== this.#attempt) return; // le bouton a pris la main
		if (supported) await this.#run(true);
	}

	stop(): void {
		this.#attempt++;
		this.#suggesting = false;
		clearTimeout(this.#renewal);
		document.removeEventListener('visibilitychange', this.#renew);
		WebAuthnAbortService.cancelCeremony();
	}

	async #run(suggestion: boolean): Promise<void> {
		this.stop();
		this.#suggesting = suggestion;
		const attempt = this.#attempt;
		const isCurrent = () => attempt === this.#attempt;
		let chosen = !suggestion;
		try {
			const optionsJSON = await this.#options();
			if (!isCurrent()) return;
			if (suggestion) this.#renewal = setTimeout(this.#renew, this.#request!.expiresAt - Date.now());

			const credential = await startAuthentication({ optionsJSON, useBrowserAutofill: suggestion });
			if (!isCurrent()) return;
			clearTimeout(this.#renewal);
			chosen = true;
			this.#request = null; // le serveur ne l'accepte qu'une fois
			this.handlers.onVerifying();
			const { redirectTo } = await post<{ redirectTo: string }>('/auth/passkey/finish', {
				credential,
				redirectTo: this.handlers.redirectTo()
			});
			endPasskeyPrompt();
			await this.handlers.onSuccess(redirectTo);
		} catch (error) {
			if (!isCurrent()) return;
			this.stop();
			// Une suggestion que personne n'a demandée échoue en silence.
			if (chosen) this.handlers.onFailure(error);
		}
	}

	async #options(): Promise<PublicKeyCredentialRequestOptionsJSON> {
		if (this.#request && this.#request.expiresAt > Date.now()) return this.#request.options;
		// Partagée : deux demandes simultanées écraseraient le cookie l'une de l'autre.
		this.#loading ??= post<{ options: PublicKeyCredentialRequestOptionsJSON }>(
			'/auth/passkey/begin',
			{}
		)
			.then(({ options }) => {
				this.#request = { options, expiresAt: Date.now() + REQUEST_LIFETIME };
				return options;
			})
			.finally(() => (this.#loading = null));
		return this.#loading;
	}

	// Un onglet en arrière-plan attend d'être de nouveau visible.
	#renew = () => {
		if (!this.#suggesting) return;
		if (document.hidden) {
			document.addEventListener('visibilitychange', this.#renew, { once: true });
			return;
		}
		void this.#run(true);
	};
}

/** Nom proposé pour une nouvelle passkey, que l'utilisateur peut changer. */
export function deviceName(userAgent = navigator.userAgent): string {
	const known: [RegExp, string][] = [
		[/iPhone/, 'iPhone'],
		[/iPad/, 'iPad'],
		[/Android/, 'Android'],
		[/Macintosh/, 'Mac'],
		[/Windows/, 'Windows'],
		[/Linux|CrOS/, 'Ordinateur']
	];
	return known.find(([pattern]) => pattern.test(userAgent))?.[1] ?? 'Passkey';
}
