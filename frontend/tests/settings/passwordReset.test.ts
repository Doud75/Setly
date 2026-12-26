import { flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import ForgotPage from '../../src/routes/(auth)/forgot-password/+page.svelte';
import LoginPage from '../../src/routes/(auth)/login/+page.svelte';
import ResetPage from '../../src/routes/(public)/reset-password/+page.svelte';
import { submissions } from '../stubs/appForms';

let app: Record<string, unknown> | undefined;

function render(component: unknown, props: Record<string, unknown>) {
	app = mount(component as never, { target: document.body, props } as never);
	flushSync();
}

const text = () => document.body.textContent?.replace(/\s+/g, ' ') ?? '';
const fields = () => Object.fromEntries(new FormData(document.querySelector('form')!));

beforeEach(() => {
	submissions.length = 0;
});
afterEach(async () => {
	if (app) await unmount(app);
	app = undefined;
	document.body.innerHTML = '';
});

it.each([true, false])('connexion : lien visible seulement avec les emails (%s)', (emailEnabled) => {
	render(LoginPage, { data: { googleEnabled: false, passkeyEnabled: false, emailEnabled }, form: null });
	expect(document.querySelector('a[href="/forgot-password"]') !== null).toBe(emailEnabled);
});

describe('demande', () => {
	it('demande un nom ou une adresse', () => {
		render(ForgotPage, { form: null });
		expect(fields()).toEqual({ identifier: '' });
	});

	it("confirme sans dire si le compte existe", () => {
		render(ForgotPage, { form: { requested: true } });
		expect(document.querySelector('form')).toBeNull();
		expect(document.querySelector('[role="status"]')?.textContent).toContain('Si ce compte existe');
	});

	it('montre une erreur et garde la saisie', () => {
		render(ForgotPage, { form: { identifier: 'zoe', error: 'Trop de demandes.' } });
		expect(document.querySelector('[role="alert"]')?.textContent).toBe('Trop de demandes.');
		expect(fields()).toEqual({ identifier: 'zoe' });
	});
});

describe('page du lien', () => {
	const open = (url: string, form: unknown = null, canRequestLink = true) => {
		history.replaceState({ sveltekit: 1 }, '', url);
		render(ResetPage, { form, data: { canRequestLink } });
	};

	it("retire le token de l'adresse et n'envoie qu'une fois", () => {
		open('/reset-password#TOKEN');
		expect(location.href).not.toContain('TOKEN');
		expect(fields()).toEqual({ token: 'TOKEN', new_password: '', confirm_password: '' });
		const submit = () =>
			document
				.querySelector('form')!
				.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
		submit();
		submit();
		expect(submissions).toHaveLength(1);
	});

	it('erreur corrigeable : garde le formulaire', () => {
		open('/reset-password#TOKEN', { error: 'Trop faible.', final: false });
		expect(text()).toContain('Trop faible.');
		expect(fields()).toMatchObject({ token: 'TOKEN' });
	});

	it.each([true, false])("lien refusé : propose d'en demander un autre si c'est possible (%s)", (possible) => {
		open('/reset-password#TOKEN', { error: "Ce lien n'est plus valable.", final: true }, possible);
		expect(document.querySelector('form')).toBeNull();
		expect(text()).toContain("Ce lien n'est plus valable.");
		expect(document.querySelector('a[href="/forgot-password"]') !== null).toBe(possible);
	});

	it('sans token, explique quoi faire', () => {
		open('/reset-password');
		expect(document.querySelector('form')).toBeNull();
		expect(text()).toContain('Ouvrez de nouveau le lien reçu');
	});

	it('un second lien remplace le premier et son résultat', () => {
		open('/reset-password#PREMIER', { error: 'x', final: true });
		history.replaceState(history.state, '', '#SECOND');
		window.dispatchEvent(new HashChangeEvent('hashchange'));
		flushSync();
		expect(fields()).toMatchObject({ token: 'SECOND' });
	});
});
