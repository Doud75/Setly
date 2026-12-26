import { flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as webauthn from '@simplewebauthn/browser';
import { goto, invalidateAll } from '$app/navigation';
import { page } from '$app/state';
import DeletePasskeyForm from '$lib/components/account/DeletePasskeyForm.svelte';
import AppLayout from '../../src/routes/(app)/+layout.svelte';
import AccountPage from '../../src/routes/(app)/settings/account/+page.svelte';
import LoginPage from '../../src/routes/(auth)/login/+page.svelte';
import { submissions } from '../stubs/appForms';

vi.mock('@simplewebauthn/browser', async (importOriginal) => ({
	...(await importOriginal<typeof import('@simplewebauthn/browser')>()),
	browserSupportsWebAuthn: vi.fn(),
	browserSupportsWebAuthnAutofill: vi.fn(),
	platformAuthenticatorIsAvailable: vi.fn(),
	startAuthentication: vi.fn(),
	startRegistration: vi.fn()
}));
const browser = vi.mocked(webauthn);

type Ceremony = {
	autofill: boolean;
	options: unknown;
	resolve: (credential: unknown) => void;
	reject: (error: Error) => void;
};

let app: Record<string, unknown> | undefined;
let ceremonies: Ceremony[];
const backend = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>();

const named = (name: string) => Object.assign(new Error(name), { name });

function render(component: unknown, props: Record<string, unknown> = {}) {
	app = mount(component as never, { target: document.body, props } as never);
	flushSync();
}
async function close() {
	if (app) await unmount(app);
	app = undefined;
	document.body.innerHTML = '';
}
/** Laisse aboutir les promesses en cours, puis met la page à jour. */
async function settle() {
	for (let i = 0; i < 30; i++) await Promise.resolve();
	await new Promise((resolve) => setImmediate(resolve));
	flushSync();
}
const text = () => document.body.textContent?.replace(/\s+/g, ' ') ?? '';
const button = (label: string) =>
	[...document.querySelectorAll('button')].find((b) => b.textContent?.includes(label));
const submit = (form: Element) =>
	form.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
const callsTo = (path: string) => backend.mock.calls.filter(([url]) => url === path);

beforeEach(() => {
	vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] });
	submissions.length = 0;
	ceremonies = [];
	page.url = new URL('http://localhost/') as typeof page.url;
	localStorage.clear();
	sessionStorage.clear();
	vi.mocked(goto).mockClear();
	vi.mocked(invalidateAll).mockClear();
	browser.browserSupportsWebAuthn.mockReturnValue(true);
	browser.browserSupportsWebAuthnAutofill.mockResolvedValue(true);
	browser.platformAuthenticatorIsAvailable.mockResolvedValue(true);
	browser.startAuthentication.mockReset().mockImplementation(
		({ optionsJSON, useBrowserAutofill = false }) =>
			new Promise((resolve, reject) => {
				ceremonies.push({
					autofill: useBrowserAutofill,
					options: optionsJSON,
					resolve: resolve as Ceremony['resolve'],
					reject
				});
			})
	);
	browser.startRegistration.mockReset();
	let challenge = 0;
	backend.mockReset().mockImplementation(async (url) =>
		Response.json(url.endsWith('/begin') ? { options: { challenge: ++challenge } } : { redirectTo: '/song' })
	);
	vi.stubGlobal('fetch', backend);
});
afterEach(async () => {
	await close();
	vi.useRealTimers();
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

describe('page de connexion', () => {
	const login = async (passkeyEnabled = true) => {
		render(LoginPage, {
			data: { googleEnabled: false, passkeyEnabled, redirectTo: '/song' },
			form: null
		});
		await settle();
	};
	const username = () => document.querySelector<HTMLInputElement>('#username')!;
	const passkeyButton = () => button('Se connecter avec une passkey');

	it('sans configuration : ni bouton ni appel, connexion classique intacte', async () => {
		await login(false);
		expect(passkeyButton()).toBeUndefined();
		expect(username().autocomplete).toBe('username');
		expect(backend).not.toHaveBeenCalled();
		expect(document.querySelector('form #password')).not.toBeNull();
	});

	it('sans WebAuthn dans le navigateur : pas de bouton, connexion classique intacte', async () => {
		browser.browserSupportsWebAuthn.mockReturnValue(false);
		await login();
		expect(passkeyButton()).toBeUndefined();
		username().dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
		await settle();
		expect(backend).not.toHaveBeenCalled();
		expect(document.querySelector('form #password')).not.toBeNull();
	});

	it('propose les passkeys dans le champ, puis connecte', async () => {
		await login();
		expect(username().getAttribute('autocomplete')).toBe('username webauthn');
		expect(ceremonies.map((c) => c.autofill)).toEqual([true]);

		ceremonies[0].resolve({ id: 'C' });
		await settle();
		const [[, init]] = callsTo('/auth/passkey/finish');
		expect(JSON.parse(String(init?.body))).toEqual({ credential: { id: 'C' }, redirectTo: '/song' });
		expect(goto).toHaveBeenCalledWith('/song', { invalidateAll: true });
	});

	it('sans suggestions dans le navigateur : le bouton suffit', async () => {
		browser.browserSupportsWebAuthnAutofill.mockResolvedValue(false);
		await login();
		expect(backend).not.toHaveBeenCalled();
		passkeyButton()!.click();
		await settle();
		expect(ceremonies.map((c) => c.autofill)).toEqual([false]);
	});

	it('le bouton remplace les suggestions, avec le même challenge', async () => {
		const cancel = vi.spyOn(webauthn.WebAuthnAbortService, 'cancelCeremony');
		await login();
		cancel.mockClear();
		passkeyButton()!.click();
		expect(cancel).toHaveBeenCalled();
		ceremonies[0].reject(named('AbortError'));
		await settle();
		expect(ceremonies.map((c) => c.autofill)).toEqual([true, false]);
		expect(ceremonies[1].options).toEqual(ceremonies[0].options);
		expect(callsTo('/auth/passkey/begin')).toHaveLength(1);
		expect(passkeyButton()!.disabled).toBe(true);

		// Retourner dans le champ ne doit pas fermer la fenêtre du système.
		username().dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
		await settle();
		expect(ceremonies).toHaveLength(2);
	});

	it('un clic avant la réponse du serveur ne demande pas un second challenge', async () => {
		render(LoginPage, { data: { googleEnabled: false, passkeyEnabled: true }, form: null });
		for (let i = 0; i < 3; i++) await Promise.resolve();
		flushSync();
		passkeyButton()!.click();
		await settle();
		expect(callsTo('/auth/passkey/begin')).toHaveLength(1);
		expect(ceremonies.map((c) => c.autofill)).toEqual([false]);
	});

	it('fenêtre fermée : message neutre, puis les suggestions reviennent dans le champ', async () => {
		await login();
		passkeyButton()!.click();
		await settle();
		ceremonies[1].reject(named('NotAllowedError'));
		await settle();
		expect(document.querySelector('[role="alert"]')).toBeNull();
		expect(document.querySelector('[role="status"]')?.textContent).toContain(
			"Aucune passkey n'a été utilisée."
		);
		expect(passkeyButton()!.disabled).toBe(false);

		username().dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
		await settle();
		expect(ceremonies.map((c) => c.autofill)).toEqual([true, false, true]);
		expect(callsTo('/auth/passkey/begin')).toHaveLength(1);
	});

	it('passkey refusée : montre le message, puis demande un autre challenge', async () => {
		await login();
		const refusal = Response.json({ error: 'Passkey refusée.' }, { status: 401 });
		backend.mockResolvedValueOnce(refusal);
		ceremonies[0].resolve({ id: 'C' });
		await settle();
		expect(document.querySelector('[role="alert"]')?.textContent).toBe('Passkey refusée.');
		expect(goto).not.toHaveBeenCalled();

		passkeyButton()!.click();
		await settle();
		expect(callsTo('/auth/passkey/begin')).toHaveLength(2);
		expect(ceremonies[1].options).not.toEqual(ceremonies[0].options);
	});

	it.each([
		[503, 'SERVICE_UNAVAILABLE', 'Service indisponible.', 'Service indisponible.'],
		[429, 'RATE_LIMITED', 'Too many requests', 'Trop de tentatives.']
	])('panne %i : muette au chargement, dite après un clic', async (status, code, error, message) => {
		backend.mockImplementation(async () => Response.json({ error, code }, { status }));
		await login();
		expect(document.querySelector('[role="alert"]')).toBeNull();
		passkeyButton()!.click();
		await settle();
		expect(document.querySelector('[role="alert"]')?.textContent).toContain(message);
		expect(passkeyButton()!.disabled).toBe(false);
	});

	it("renouvelle les suggestions avant l'expiration du challenge", async () => {
		await login();
		vi.advanceTimersByTime(4 * 60 * 1000);
		ceremonies[0].reject(named('AbortError'));
		await settle();
		expect(ceremonies.map((c) => c.autofill)).toEqual([true, true]);
		expect(ceremonies[1].options).not.toEqual(ceremonies[0].options);
	});

	it('annule la demande en quittant la page', async () => {
		await login();
		const cancel = vi.spyOn(webauthn.WebAuthnAbortService, 'cancelCeremony');
		await close();
		expect(cancel).toHaveBeenCalled();
		vi.advanceTimersByTime(10 * 60 * 1000);
		await settle();
		expect(ceremonies).toHaveLength(1);
	});
});

describe('Mon Compte', () => {
	const passkey = (id: number, name = `Passkey ${id}`) => ({
		id,
		name,
		created_at: '2026-12-01T10:00:00Z',
		last_used_at: null as string | null
	});
	const google = { provider: 'google', email: 'zoe@exemple.test', created_at: '2026-12-25' };
	const account = async (passkeys: unknown, options: Record<string, unknown> = {}) => {
		const { hasPassword = true, identities = [], googleEnabled = false, passkeyEnabled = true, confirmedAction = null, form = null } = options;
		render(AccountPage, {
			data: {
				apiTokens: [],
				loginMethods: { has_password: hasPassword, identities },
				confirmedAction,
				googleEnabled,
				passkeyEnabled,
				passkeys
			},
			form
		});
		await settle();
	};
	const addForm = () => document.querySelector('#passkey_name')?.closest('form') ?? null;
	const type = (selector: string, value: string) => {
		const input = document.querySelector<HTMLInputElement>(selector)!;
		input.value = value;
		input.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
	};

	it('sans configuration : aucune mention', async () => {
		await account(null, { passkeyEnabled: false });
		expect(text().toLowerCase()).not.toContain('passkey');
	});

	it('liste nom, date et dernière utilisation, sans interpréter le HTML', async () => {
		await account([
			passkey(1, '<img src=x>'),
			{ ...passkey(2), last_used_at: '2026-12-20T10:00:00Z' }
		]);
		const items = [...document.querySelectorAll('#passkeys li')].map((li) => li.textContent);
		expect(items[0]).toContain('<img src=x>');
		expect(items[0]).toContain('Ajoutée le 01/12/2026');
		expect(items[0]).toContain('Jamais utilisée');
		expect(items[1]).toContain('Dernière utilisation le 20/12/2026');
		expect(document.querySelector('#passkeys li img')).toBeNull();
		expect(text()).not.toContain('Google');
	});

	it.each([
		['une', [passkey(1)], 'La passkey de ce compte permettra'],
		['plusieurs', [passkey(1), passkey(2)], 'Les 2 passkeys de ce compte permettront']
	])('changement de mot de passe : prévient et mène à la liste (%s)', async (_name, list, message) => {
		await account(list);
		const link = document.querySelector('a[href="#passkeys"]');
		expect(link?.closest('p')?.textContent?.replace(/\s+/g, ' ')).toContain(message);
		expect(document.querySelector('#passkeys li')).not.toBeNull();
	});

	it('changement de mot de passe : ne prévient pas sans passkey', async () => {
		await account([]);
		expect(document.querySelector('a[href="#passkeys"]')).toBeNull();
	});

	it('ajoute avec le nom et le mot de passe', async () => {
		browser.startRegistration.mockResolvedValue({ id: 'C' } as never);
		await account([]);
		type('#passkey_name', 'Mac');
		type('#passkey_current_password', 'secret');
		backend.mockImplementation(async (url) =>
			Response.json(url.endsWith('/begin') ? { options: { challenge: 'X' } } : passkey(1, 'Mac'))
		);
		submit(addForm()!);
		submit(addForm()!); // double clic
		await settle();

		expect(backend.mock.calls.map(([url, init]) => [url, JSON.parse(String(init?.body))])).toEqual([
			['/auth/passkey/register/begin', { name: 'Mac', current_password: 'secret' }],
			['/auth/passkey/register/finish', { credential: { id: 'C' } }]
		]);
		expect(browser.startRegistration).toHaveBeenCalledWith({ optionsJSON: { challenge: 'X' } });
		expect(text()).toContain('La passkey « Mac » est ajoutée.');
		expect(document.querySelector<HTMLInputElement>('#passkey_current_password')!.value).toBe('');
		expect(invalidateAll).toHaveBeenCalled();
	});

	it("mauvais mot de passe : n'ouvre pas la fenêtre du système", async () => {
		await account([]);
		backend.mockResolvedValue(
			Response.json({ error: 'Mot de passe incorrect.', code: 'WRONG_CURRENT_PASSWORD' }, { status: 401 })
		);
		submit(addForm()!);
		await settle();
		expect(browser.startRegistration).not.toHaveBeenCalled();
		expect(document.querySelector('#passkeys [role="alert"]')?.textContent).toBe('Mot de passe incorrect.');
	});

	it("fenêtre fermée : rien d'alarmant, et rien d'ajouté", async () => {
		browser.startRegistration.mockRejectedValue(named('NotAllowedError'));
		await account([]);
		submit(addForm()!);
		await settle();
		expect(document.querySelector('#passkeys [role="alert"]')).toBeNull();
		expect(text()).toContain("Ajout interrompu : aucune passkey n'a été ajoutée.");
		expect(callsTo('/auth/passkey/register/finish')).toHaveLength(0);
	});

	it('appareil déjà enregistré : le dit', async () => {
		browser.startRegistration.mockRejectedValue(
			new webauthn.WebAuthnError({
				message: 'x',
				code: 'ERROR_AUTHENTICATOR_PREVIOUSLY_REGISTERED',
				cause: named('InvalidStateError')
			})
		);
		await account([]);
		submit(addForm()!);
		await settle();
		expect(text()).toContain('Cet appareil a déjà une passkey pour ce compte.');
	});

	it("sans mot de passe : ne le demande pas pour l'ajout", async () => {
		await account([], { hasPassword: false, confirmedAction: 'passkey' });
		expect(addForm()!.querySelector('input[type="password"]')).toBeNull();
	});

	it("sans mot de passe : confirme avec Google avant l'ajout", async () => {
		await account([], { hasPassword: false, identities: [google], googleEnabled: true });
		expect(addForm()).toBeNull();
		const action = document.querySelector<HTMLInputElement>('#passkeys input[name="action"]');
		expect(action?.value).toBe('passkey');
	});

	it.each([
		['navigateur sans WebAuthn', false, 1, 'Ce navigateur ne permet pas'],
		['limite atteinte', true, 10, 'le maximum']
	])("pas d'ajout : %s", async (_name, supported, count, message) => {
		browser.browserSupportsWebAuthn.mockReturnValue(supported);
		await account(Array.from({ length: count }, (_, i) => passkey(i + 1)));
		expect(addForm()).toBeNull();
		expect(text()).toContain(message);
		expect(button('Supprimer')).toBeDefined();
	});

	it.each([
		['mot de passe', { hasPassword: true }, 1, true],
		['autre passkey', { hasPassword: false }, 2, true],
		['Google', { hasPassword: false, identities: [google], googleEnabled: true }, 1, true],
		['Google désactivé', { hasPassword: false, identities: [google] }, 1, false],
		['rien', { hasPassword: false }, 1, false]
	])('suppression selon les autres moyens de connexion : %s', async (_name, options, count, expected) => {
		await account(
			Array.from({ length: count }, (_, i) => passkey(i + 1)),
			options
		);
		expect(button('Supprimer') !== undefined).toBe(expected);
		expect(text().includes("C'est votre seul moyen de connexion")).toBe(!expected);
	});

	it('une passkey ne permet pas de délier Google sans mot de passe', async () => {
		await account([passkey(1)], { hasPassword: false, identities: [google], googleEnabled: true });
		expect(document.querySelector('form[action="?/unlinkGoogle"]')).toBeNull();
	});

	it.each([true, false])('suppression : demande le mot de passe si le compte en a un (%s)', (hasPassword) => {
		render(DeletePasskeyForm, { passkey: passkey(3, '<b>Mac</b>'), hasPassword, close: () => {} });
		const fields = Object.fromEntries(new FormData(document.querySelector('form')!));
		expect(fields).toEqual({ passkey_id: '3', ...(hasPassword && { current_password: '' }) });
		expect(text()).toContain('<b>Mac</b>');
	});

	it('signale une liste illisible', async () => {
		await account(null);
		expect(text()).toContain('Impossible de charger vos passkeys.');
		expect(addForm()).toBeNull();
	});
});

describe('proposition après la connexion', () => {
	const loginWithPassword = async (result = { type: 'redirect' }, passkeyEnabled = true) => {
		render(LoginPage, { data: { googleEnabled: false, passkeyEnabled }, form: null });
		submit(document.querySelector('#password')!.closest('form')!);
		await submissions.at(-1)!.respond(result);
		await close();
	};
	const openApp = async (has_email = true) => {
		await close();
		const user = { id: 1, username: 'zoe', band_name: '', role: '', has_email };
		render(AppLayout, { data: { user, userBands: [] } });
		await settle();
	};
	const prompts = () =>
		[...document.querySelectorAll('aside[aria-label]')].map((a) => a.getAttribute('aria-label'));

	it('une seule fois par appareil, avec un lien vers les passkeys', async () => {
		await loginWithPassword();
		await openApp();
		expect(prompts()).toEqual(['Passkey']);
		expect(document.querySelector('aside a')?.getAttribute('href')).toBe('/settings/account#passkeys');
		button('Non merci')!.click();
		flushSync();
		expect(prompts()).toEqual([]);

		await loginWithPassword();
		await openApp();
		expect(prompts()).toEqual([]);
	});

	it("jamais en même temps que celle de l'email", async () => {
		await loginWithPassword();
		await openApp(false);
		expect(prompts()).toEqual(['Passkey']);
		button('Non merci')!.click();
		flushSync();
		expect(prompts()).toEqual([]);

		await openApp(false);
		expect(prompts()).toEqual(['Adresse email']);
	});

	it("appareil incompatible : laisse la place à celle de l'email", async () => {
		browser.platformAuthenticatorIsAvailable.mockResolvedValue(false);
		await loginWithPassword();
		await openApp(false);
		expect(prompts()).toEqual(['Adresse email']);
	});

	it.each([
		['connexion refusée', { type: 'failure' }, true],
		['passkeys désactivées', { type: 'redirect' }, false]
	])('pas de proposition : %s', async (_name, result, passkeyEnabled) => {
		await loginWithPassword(result, passkeyEnabled);
		await openApp();
		expect(prompts()).toEqual([]);
	});

	it('pas de proposition après une connexion par passkey', async () => {
		render(LoginPage, { data: { googleEnabled: false, passkeyEnabled: true }, form: null });
		await settle();
		ceremonies[0].resolve({ id: 'C' });
		await settle();
		await loginWithPassword();
		await openApp();
		expect(prompts()).toEqual([]);
	});

	it('stockage refusé : la connexion et les pages fonctionnent, sans proposition', async () => {
		for (const method of ['getItem', 'setItem', 'removeItem'] as const) {
			vi.spyOn(Storage.prototype, method).mockImplementation(() => {
				throw new Error('refusé');
			});
		}
		await loginWithPassword();
		await openApp();
		expect(prompts()).toEqual([]);
	});
});
