import { flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from '$app/state';
import EmailPrompt from '$lib/components/account/EmailPrompt.svelte';
import AppLayout from '../../src/routes/(app)/+layout.svelte';
import AccountPage from '../../src/routes/(app)/settings/account/+page.svelte';
import SignupPage from '../../src/routes/(auth)/signup/+page.svelte';
import ConfirmPage from '../../src/routes/(public)/confirm-email/+page.svelte';
import { submissions } from '../stubs/appForms';

let app: Record<string, unknown> | undefined;

function render(component: unknown, props: Record<string, unknown> = {}) {
	app = mount(component as never, { target: document.body, props } as never);
	flushSync();
}

async function close() {
	if (app) await unmount(app);
	app = undefined;
	document.body.innerHTML = '';
}

function fieldsOf(action: string) {
	const form = document.querySelector<HTMLFormElement>(`form[action="${action}"]`);
	return form && Object.fromEntries(new FormData(form));
}

const text = () => document.body.textContent?.replace(/\s+/g, ' ') ?? '';
const button = (label: string) =>
	[...document.querySelectorAll('button')].find((b) => b.textContent?.includes(label));

beforeEach(() => {
	submissions.length = 0;
	page.url = new URL('http://localhost/') as typeof page.url;
	localStorage.clear();
	history.replaceState(null, '', '/');
});
afterEach(async () => {
	await close();
	vi.useRealTimers();
	vi.restoreAllMocks();
});

describe('Mon Compte', () => {
	const account = (
		emailStatus: unknown,
		{ hasPassword = true, confirmedAction = null as string | null, emailEnabled = true, form = null as unknown } = {}
	) =>
		render(AccountPage, {
			data: {
				apiTokens: [],
				loginMethods: { has_password: hasPassword, identities: [] },
				confirmedAction,
				googleEnabled: false,
				emailEnabled,
				emailStatus
			},
			form
		});

	const warning = () =>
		document.querySelector('a[href="#email"]')?.closest('p')?.textContent?.replace(/\s+/g, ' ');

	it("ne mentionne pas l'email quand l'envoi n'est pas configuré", () => {
		account(null, { emailEnabled: false });
		expect(text().toLowerCase()).not.toContain('email');
	});

	it("sans email : permet seulement de l'ajouter, avec le mot de passe", () => {
		account({ email: null, pending_email: null });
		expect(fieldsOf('?/saveEmail')).toEqual({ email: '', current_password: '' });
		expect(warning()).toBeUndefined();
		expect(fieldsOf('?/resendEmail')).toBeNull();
		expect(fieldsOf('?/removeEmail')).toBeNull();
	});

	it('en attente : permet de renvoyer sans mot de passe, et de retirer', () => {
		account({ email: null, pending_email: 'zoe@exemple.test' });
		expect(text()).toContain('zoe@exemple.test — en attente de confirmation');
		expect(warning()).toContain("La confirmation de l'adresse email zoe@exemple.test sera annulée");
		expect(warning()).not.toContain('restera liée');
		expect(fieldsOf('?/resendEmail')).toEqual({});
		expect(fieldsOf('?/removeEmail')).toEqual({ current_password: '' });
	});

	it("changement en cours : l'ancienne adresse reste affichée comme active", () => {
		account({ email: 'ancienne@exemple.test', pending_email: 'zoe@exemple.test' });
		expect(text()).toContain('ancienne@exemple.test — confirmée');
		expect(text()).toContain('votre adresse actuelle reste active');
		expect(warning()).toContain("L'adresse email ancienne@exemple.test restera liée à ce compte");
		expect(warning()).toContain('zoe@exemple.test sera annulée');
	});

	it("changement de mot de passe : montre l'adresse confirmée et mène au retrait", () => {
		account({ email: 'zoe@exemple.test', pending_email: null });
		expect(warning()).toContain("L'adresse email zoe@exemple.test restera liée à ce compte");
		expect(warning()).not.toContain('annulée');
		const target = document.querySelector('a[href="#email"]')!.getAttribute('href')!;
		expect(document.querySelector(`${target} form[action="?/removeEmail"]`)).not.toBeNull();
	});

	it("compte créé par un admin : prévient que l'adresse sera retirée", () => {
		account({ email: 'zoe@exemple.test', pending_email: null, removed_on_password_change: true });
		expect(warning()).toContain('sera retirée');
		expect(warning()).not.toContain('restera liée');
	});

	it('compte sans mot de passe : ne le demande pas', () => {
		account({ email: 'zoe@exemple.test', pending_email: null }, { hasPassword: false });
		expect(fieldsOf('?/saveEmail')).toBeNull();
		expect(document.querySelector('#email')?.textContent).toContain('confirmer avec Google');
		expect(fieldsOf('?/removeEmail')).toEqual({});
	});

	it('compte sans mot de passe : ajoute une adresse une fois confirmé avec Google', () => {
		account({ email: null, pending_email: null }, { hasPassword: false, confirmedAction: 'email' });
		expect(fieldsOf('?/saveEmail')).toEqual({ email: '' });
	});

	it('envoi impossible : le dit et propose de renvoyer', () => {
		const form = { emailError: "L'email n'a pas pu être envoyé." };
		account({ email: null, pending_email: 'zoe@exemple.test' }, { form });
		expect(document.querySelector('#email [role="alert"]')?.textContent).toBe(form.emailError);
		expect(button("Renvoyer l'email")).toBeDefined();
	});

	it('signale un état illisible', () => {
		account(null);
		expect(text()).toContain('Impossible de charger votre adresse email.');
		expect(fieldsOf('?/saveEmail')).toBeNull();
	});
});

describe('inscription', () => {
	const input = () => document.querySelector<HTMLInputElement>('input[name="email"]');

	it.each([true, false])('champ facultatif, si configuré (%s)', (emailEnabled) => {
		render(SignupPage, { data: { googleEnabled: false, emailEnabled }, form: null });
		expect(input() !== null).toBe(emailEnabled);
		expect(input()?.required ?? false).toBe(false);
		if (!emailEnabled) expect(text().toLowerCase()).not.toContain('email');
	});

	it('garde la saisie et montre son erreur', () => {
		const form = {
			data: { username: 'zoe', email: 'zoe@' },
			errors: { email: 'Adresse invalide.' }
		};
		render(SignupPage, { data: { googleEnabled: false, emailEnabled: true }, form });
		expect(input()?.value).toBe('zoe@');
		expect(text()).toContain('Adresse invalide.');
	});
});

describe("message d'incitation", () => {
	const DAY = 24 * 60 * 60 * 1000;
	const visible = () => document.querySelector('aside[aria-label="Adresse email"]') !== null;

	it.each([
		[false, true],
		[true, false],
		[undefined, false]
	])('email confirmé : %s, affiché : %s', (has_email, expected) => {
		const user = { id: 1, username: 'zoe', band_name: '', role: '', has_email };
		render(AppLayout, { data: { user, userBands: [] } });
		expect(visible()).toBe(expected);
	});

	it("reste masqué 30 jours sur l'appareil", async () => {
		vi.useFakeTimers({ toFake: ['Date'] });
		render(EmailPrompt);
		expect(document.querySelector('aside a')?.getAttribute('href')).toBe('/settings/account#email');
		button('Plus tard')!.click();
		flushSync();
		expect(visible()).toBe(false);

		for (const [days, expected] of [
			[29, false],
			[2, true]
		] as const) {
			await close();
			vi.advanceTimersByTime(days * DAY);
			render(EmailPrompt);
			expect(visible()).toBe(expected);
		}
	});

	it('fonctionne quand le navigateur refuse le stockage', () => {
		for (const method of ['getItem', 'setItem'] as const) {
			vi.spyOn(Storage.prototype, method).mockImplementation(() => {
				throw new Error('refusé');
			});
		}
		render(EmailPrompt);
		expect(visible()).toBe(true);
		button('Plus tard')!.click();
		flushSync();
		expect(visible()).toBe(false);
	});
});

describe('page de confirmation', () => {
	const open = (url: string, form: unknown = null) => {
		history.replaceState({ sveltekit: 1 }, '', url);
		render(ConfirmPage, { form });
	};
	const submit = () =>
		document
			.querySelector('form')!
			.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));

	it("retire le token de l'adresse et ne confirme qu'après un clic", () => {
		open('/confirm-email#TOKEN');
		expect(location.href).not.toContain('TOKEN');
		expect(location.pathname).toBe('/confirm-email');
		expect(history.state).toEqual({ sveltekit: 1 });
		expect(submissions).toHaveLength(0);

		const form = document.querySelector('form')!;
		expect(form.method).toBe('post');
		expect(Object.fromEntries(new FormData(form))).toEqual({ token: 'TOKEN' });
		submit();
		submit(); // avant même que le bouton soit désactivé
		expect(submissions).toHaveLength(1);
	});

	it('sans token, explique quoi faire', () => {
		open('/confirm-email');
		expect(document.querySelector('form')).toBeNull();
		// Aussi ce que voit quelqu'un qui recharge la page après avoir confirmé.
		expect(text()).toContain('Si vous venez de voir que votre adresse est confirmée');
		expect(text()).toContain('ouvrez de nouveau le lien reçu par email');
	});

	it('un second lien ouvert dans le même onglet remplace le premier et son résultat', () => {
		open('/confirm-email#PREMIER', { confirmed: true });
		expect(document.querySelector('form')).toBeNull();

		history.replaceState(history.state, '', '#SECOND');
		window.dispatchEvent(new HashChangeEvent('hashchange'));
		flushSync();
		expect(Object.fromEntries(new FormData(document.querySelector('form')!))).toEqual({
			token: 'SECOND'
		});
		expect(location.href).not.toContain('SECOND');
		expect(submissions).toHaveLength(0);
	});

	it.each([
		['succès', { confirmed: true }, 'Votre adresse email est confirmée.', false],
		[
			'lien refusé',
			{ error: "Ce lien n'est plus valable.", final: true },
			"Ce lien n'est plus valable.",
			false
		],
		['panne', { error: 'Réessayez plus tard.', final: false }, 'Réessayez plus tard.', true]
	])('%s', (_name, form, message, canRetry) => {
		open('/confirm-email#TOKEN', form);
		expect(text()).toContain(message);
		expect(document.querySelector('form') !== null).toBe(canRetry);
	});
});
