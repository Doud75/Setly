import { flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { page } from '$app/state';
import GoogleButton from '$lib/components/account/GoogleButton.svelte';
import AccountPage from '../../src/routes/(app)/settings/account/+page.svelte';
import LoginPage from '../../src/routes/(auth)/login/+page.svelte';
import UsernamePage from '../../src/routes/(auth)/signup/google/+page.svelte';
import { submissions } from '../stubs/appForms';

let app: Record<string, unknown> | undefined;

function render(component: unknown, props: Record<string, unknown>, path = '/') {
	page.url = new URL(path, 'http://localhost') as typeof page.url;
	app = mount(component as never, { target: document.body, props } as never);
	flushSync();
}

/** Champs que le navigateur enverrait pour ce formulaire. */
function fieldsOf(action: string) {
	const form = document.querySelector<HTMLFormElement>(`form[action="${action}"]`);
	return form && Object.fromEntries(new FormData(form));
}

beforeEach(() => {
	submissions.length = 0;
});
afterEach(async () => {
	if (app) await unmount(app);
	app = undefined;
	document.body.innerHTML = '';
});

describe('GoogleButton', () => {
	it('envoie la page de départ et la destination', () => {
		render(GoogleButton, { redirectTo: '/join/abc' }, '/signup?redirectTo=/join/abc');
		expect(document.querySelector('form')?.method).toBe('post');
		expect(fieldsOf('/auth/google')).toEqual({
			mode: 'login',
			from: '/signup',
			redirectTo: '/join/abc'
		});
	});

	it("n'envoie pas de destination quand il n'y en a pas", () => {
		render(GoogleButton, {}, '/login');
		expect(fieldsOf('/auth/google')).toEqual({ mode: 'login', from: '/login' });
	});
});

describe('page du compte', () => {
	const google = { provider: 'google', email: 'zoe@exemple.test', created_at: '2026-12-25' };
	const account = (has_password: boolean, identities: unknown[], extra = {}, path?: string) =>
		render(
			AccountPage,
			{
				data: { apiTokens: [], loginMethods: { has_password, identities }, googleEnabled: true },
				form: null,
				...extra
			},
			path ?? '/settings/account'
		);
	const text = () => document.body.textContent;

	it('avec un mot de passe : le demande pour lier', () => {
		account(true, []);
		expect(fieldsOf('/auth/google')).toEqual({
			mode: 'link',
			from: '/settings/account',
			current_password: ''
		});
		expect(fieldsOf('?/changePassword')).toHaveProperty('current_password');
		expect(fieldsOf('?/setPassword')).toBeNull();
	});

	it("avec un mot de passe : le demande pour délier, et montre l'email lié", () => {
		account(true, [google]);
		expect(fieldsOf('?/unlinkGoogle')).toEqual({ current_password: '' });
		expect(fieldsOf('/auth/google')).toBeNull();
		expect(text()).toContain('zoe@exemple.test');
	});

	const data = (extra = {}) => ({
		data: {
			apiTokens: [],
			loginMethods: { has_password: false, identities: [google] },
			googleEnabled: true,
			...extra
		}
	});

	it('sans mot de passe : confirme avec Google avant de le définir, et ne permet pas de délier', () => {
		account(false, [google]);
		expect(fieldsOf('/auth/google')).toEqual({
			mode: 'confirm',
			from: '/settings/account',
			action: 'password'
		});
		expect(fieldsOf('?/setPassword')).toBeNull();
		expect(fieldsOf('?/changePassword')).toBeNull();
		expect(fieldsOf('?/unlinkGoogle')).toBeNull();
		expect(text()).toContain('Définir un mot de passe');
		expect(text()).toContain("c'est Google qui confirme vos actions sensibles");
	});

	it('sans mot de passe : propose de le définir une fois confirmé', () => {
		account(false, [google], data({ confirmedAction: 'password' }));
		expect(fieldsOf('?/setPassword')).toEqual({ new_password: '', confirm_password: '' });
		expect(fieldsOf('/auth/google')).toBeNull();
	});

	it('redemande de confirmer quand la confirmation est refusée', () => {
		const form = { error: 'Confirmez.', confirmationNeeded: true };
		account(false, [google], { ...data({ confirmedAction: 'password' }), form });
		expect(fieldsOf('?/setPassword')).toBeNull();
		expect(fieldsOf('/auth/google')).toMatchObject({ mode: 'confirm' });
		expect(document.querySelector('#password [role="alert"]')?.textContent).toBe('Confirmez.');
	});

	it("montre l'échec d'une confirmation dans la section concernée", () => {
		account(false, [google], {}, '/settings/account?google=other&action=password');
		expect(document.querySelector('#password [role="alert"]')?.textContent).toContain("Ce n'est pas le compte Google");
		expect(document.querySelector('#login-methods [role="status"]')?.textContent?.trim()).toBe('');
	});

	it('Google désactivé : explique pourquoi rien ne peut être confirmé', () => {
		account(false, [google], data({ googleEnabled: false }));
		expect(fieldsOf('/auth/google')).toBeNull();
		expect(fieldsOf('?/setPassword')).toBeNull();
		expect(text()).toContain('désactivée sur ce site');
	});

	it('sans mot de passe : ne le demande pas pour lier', () => {
		account(false, []);
		const form = document.querySelector<HTMLFormElement>('#login-methods form[action="/auth/google"]');
		expect(Object.fromEntries(new FormData(form!))).toEqual({ mode: 'link', from: '/settings/account' });
	});

	it.each([true, false])('annonce les effets du mot de passe (existant : %s)', (hasPassword) => {
		account(hasPassword, []);
		expect(text()).toContain('Vos autres appareils seront déconnectés.');
		expect(text()).toContain("Vos tokens d'accès API seront révoqués");
	});

	it.each([
		['email connu', true, google, 'Le compte Google zoe@exemple.test pourra', 'déliez-le.'],
		['email inconnu', true, { ...google, email: null }, 'Le compte Google lié pourra', 'déliez-le.'],
		['sans mot de passe', false, google, 'zoe@exemple.test', 'dès que votre mot de passe est défini.']
	])('prévient que Google permet toujours de se connecter : %s', (_name, hasPassword, identity, ...expected) => {
		account(hasPassword, [identity]);
		const link = document.querySelector('a[href="#login-methods"]');
		const warning = link?.closest('p')?.textContent?.replace(/\s+/g, ' ');
		for (const part of expected) expect(warning).toContain(part);
		expect(document.querySelector('#login-methods')?.textContent).toContain('Google');
	});

	it.each([
		['aucun compte lié', [], true],
		['Google désactivé', [google], false]
	])('ne prévient pas : %s', (_name, identities, googleEnabled) => {
		const data = { apiTokens: [], loginMethods: { has_password: true, identities }, googleEnabled };
		account(true, [], { data });
		expect(document.querySelector('a[href="#login-methods"]')).toBeNull();
	});

	it("montre le résultat du passage par Google, jusqu'à la prochaine action", async () => {
		account(true, [google], {}, '/settings/account?google=linked');
		expect(text()).toContain('Votre compte Google est lié.');
		await unmount(app!);
		app = undefined;

		account(true, [], { form: { googleUnlinked: true } }, '/settings/account?google=linked');
		expect(text()).not.toContain('Votre compte Google est lié.');
		expect(text()).toContain('Votre compte Google est délié.');
	});

	it('reste sans Google quand il est désactivé', () => {
		render(AccountPage, {
			data: {
				apiTokens: [],
				loginMethods: { has_password: true, identities: [] },
				googleEnabled: false
			},
			form: null
		});
		expect(text()).not.toContain('Google');
	});
});

describe('page de connexion', () => {
	it('annonce le changement de mot de passe, jusqu\'à la prochaine action', async () => {
		const path = '/login?password=changed';
		render(LoginPage, { data: { googleEnabled: false }, form: null }, path);
		const status = () => document.querySelector('[role="status"]')?.textContent ?? null;
		expect(status()).toContain('Votre mot de passe a été modifié.');
		await unmount(app!);
		app = undefined;

		render(LoginPage, { data: { googleEnabled: false }, form: { error: 'x' } }, path);
		expect(status()).toBeNull();
	});
});

describe("choix du nom d'utilisateur", () => {
	const submit = () =>
		document
			.querySelector('form')!
			.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
	const button = () => document.querySelector<HTMLButtonElement>('button')!;

	it('bloque un double envoi, puis permet de corriger', async () => {
		render(UsernamePage, { data: { suggestedUsername: 'Zoe' }, form: null }, '/signup/google');
		expect(document.querySelector('input')!.value).toBe('Zoe');

		submit();
		submit(); // avant même que le bouton soit désactivé
		flushSync();
		expect(submissions).toHaveLength(1);
		expect(button().disabled).toBe(true);

		await submissions[0].respond();
		flushSync();
		expect(button().disabled).toBe(false);
		submit();
		expect(submissions).toHaveLength(2);
	});
});
