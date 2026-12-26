// @vitest-environment node
import { readFileSync } from 'node:fs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { env } from '$env/dynamic/private';
import { isEmailEnabled } from '../../src/lib/server/email';
import { validateEmail } from '../../src/lib/validation';
import { handle } from '../../src/hooks.server';
import { load as rootLoad } from '../../src/routes/+layout';
import {
	actions as accountActions,
	load as accountLoad
} from '../../src/routes/(app)/settings/account/+page.server';
import {
	actions as signupActions,
	load as signupLoad
} from '../../src/routes/(auth)/signup/+page.server';
import { load as signupPageLoad } from '../../src/routes/(auth)/signup/+page';
import {
	actions as confirmActions,
	load as confirmLoad
} from '../../src/routes/(public)/confirm-email/+page.server';

const VARIABLES = [
	'SMTP_HOST',
	'SMTP_PORT',
	'SMTP_USERNAME',
	'SMTP_PASSWORD',
	'SMTP_FROM',
	'ORIGIN'
];
const SESSION = { token: 'jwt', refresh_token: 'refresh', bands: [] };

function fakeEvent(
	fields: Record<string, string> = {},
	respond: () => Response | Promise<Response> = () => Response.json({})
) {
	const url = new URL('http://localhost/');
	return {
		url,
		locals: { user: { id: 1 } },
		cookies: { get: vi.fn(), set: vi.fn(), delete: vi.fn() },
		request: new Request(url, { method: 'POST', body: new URLSearchParams(fields) }),
		fetch: vi.fn<(input: string, init?: RequestInit) => Promise<Response>>(async () => respond())
	};
}

const run = async (handler: unknown, event: unknown) =>
	(handler as (event: unknown) => unknown)(event);

beforeEach(() => {
	for (const name of VARIABLES) env[name] = 'valeur';
	vi.spyOn(console, 'error').mockImplementation(() => {});
});
afterEach(() => {
	for (const name of Object.keys(env)) delete env[name];
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
});

describe('configuration', () => {
	it.each(VARIABLES)('tout est désactivé sans %s', async (name) => {
		expect(isEmailEnabled()).toBe(true);
		env[name] = '';
		expect(isEmailEnabled()).toBe(false);
		expect(await run(signupLoad, {})).toEqual({ emailEnabled: false });
		await expect(run(confirmLoad, {})).rejects.toMatchObject({ status: 404 });
		await expect(run(confirmActions.default, fakeEvent({ token: 'T' }))).rejects.toMatchObject({
			status: 404
		});

		const event = fakeEvent();
		expect(await run(accountLoad, event)).toMatchObject({ emailEnabled: false, emailStatus: null });
		expect(event.fetch).toHaveBeenCalledTimes(2);
		expect(event.fetch.mock.calls.map(([path]) => path)).not.toContain('/api/user/email');
	});
});

describe('page du compte', () => {
	const status = { email: 'zoe@exemple.test', pending_email: null };

	it("charge l'état de l'email", async () => {
		const event = fakeEvent({}, () => Response.json(status));
		expect(await run(accountLoad, event)).toMatchObject({
			emailEnabled: true,
			emailStatus: status
		});
		expect(event.fetch.mock.calls.map(([path]) => path)).toContain('/api/user/email');
	});

	it.each([
		[
			'saveEmail',
			accountActions.saveEmail,
			{ email: ' zoe@exemple.test ', current_password: 'secret' },
			['PUT', '/api/user/email', { email: 'zoe@exemple.test', current_password: 'secret' }]
		],
		['resendEmail', accountActions.resendEmail, {}, ['POST', '/api/user/email/resend', undefined]]
	] as const)(
		"%s : distingue un email envoyé d'un échec",
		async (_name, action, fields, [method, path, body]) => {
			const event = fakeEvent(fields, () => Response.json({ sent: true }, { status: 201 }));
			expect(await run(action, event)).toEqual({
				emailMessage: expect.stringContaining('Email envoyé')
			});
			const [calledPath, init] = event.fetch.mock.calls[0];
			expect([init?.method, calledPath, init?.body && JSON.parse(String(init.body))]).toEqual([
				method,
				path,
				body
			]);

			// Pas un `fail` : la page se recharge et montre la demande, avec son bouton « Renvoyer ».
			const notSent = fakeEvent(fields, () => Response.json({ sent: false }, { status: 201 }));
			expect(await run(action, notSent)).toEqual({
				emailError: expect.stringContaining("n'a pas pu être envoyé")
			});
		}
	);

	it('refuse une adresse invalide sans appeler le backend', async () => {
		const event = fakeEvent({ email: 'zoe' });
		expect(await run(accountActions.saveEmail, event)).toMatchObject({
			status: 400,
			data: { emailError: expect.any(String) }
		});
		expect(event.fetch).not.toHaveBeenCalled();
	});

	it('retire avec le mot de passe', async () => {
		const event = fakeEvent(
			{ current_password: 'secret' },
			() => new Response(null, { status: 204 })
		);
		expect(await run(accountActions.removeEmail, event)).toEqual({
			emailMessage: expect.stringContaining('retirée')
		});
		expect(event.fetch).toHaveBeenCalledWith(
			'/api/user/email',
			expect.objectContaining({
				method: 'DELETE',
				body: JSON.stringify({ current_password: 'secret' })
			})
		);
	});

	describe.each([
		['saveEmail', accountActions.saveEmail, { email: 'zoe@exemple.test' }],
		['resendEmail', accountActions.resendEmail, {}],
		['removeEmail', accountActions.removeEmail, {}]
	])('%s', (_name, action, fields) => {
		it.each([
			[429, 'RATE_LIMITED'],
			[401, 'WRONG_CURRENT_PASSWORD']
		])('montre le refus du backend (%i)', async (code, reason) => {
			const event = fakeEvent(fields, () =>
				Response.json({ code: reason, error: 'Refusé.' }, { status: code })
			);
			expect(await run(action, event)).toMatchObject({
				status: code,
				data: { emailError: 'Refusé.' }
			});
		});

		it('survit à une panne', async () => {
			const event = fakeEvent(fields, () => Promise.reject(new Error('panne')));
			expect(await run(action, event)).toMatchObject({
				status: 500,
				data: { emailError: expect.any(String) }
			});
		});
	});
});

describe('inscription', () => {
	const account = { username: 'zoe', password: 'Password123!' };
	const sentBody = (event: ReturnType<typeof fakeEvent>) =>
		JSON.parse(String(event.fetch.mock.calls[0][1]?.body));

	it.each([
		['avec un email', { email: ' zoe@exemple.test ' }, { ...account, email: 'zoe@exemple.test' }],
		['avec un champ vide', { email: '' }, account],
		['sans champ', {}, account]
	])('%s', async (_name, fields, expected) => {
		const event = fakeEvent({ ...account, ...fields }, () =>
			Response.json(SESSION, { status: 201 })
		);
		await expect(run(signupActions.default, event)).rejects.toMatchObject({
			status: 303,
			location: '/dashboard'
		});
		expect(sentBody(event)).toEqual(expected);
	});

	it('refuse un format invalide et garde la saisie', async () => {
		const event = fakeEvent({ ...account, email: 'zoe@' });
		expect(await run(signupActions.default, event)).toMatchObject({
			status: 400,
			data: { data: { username: 'zoe', email: 'zoe@' }, errors: { email: expect.any(String) } }
		});
		expect(event.fetch).not.toHaveBeenCalled();
	});

	it("ignore l'email quand l'envoi n'est pas configuré", async () => {
		env.SMTP_HOST = '';
		const event = fakeEvent({ ...account, email: 'zoe@' }, () =>
			Response.json(SESSION, { status: 201 })
		);
		await expect(run(signupActions.default, event)).rejects.toMatchObject({ status: 303 });
		expect(sentBody(event)).toEqual(account);
	});

	it('transmet la configuration à la page', async () => {
		const url = new URL('http://localhost/signup?redirectTo=/join/abc');
		expect(await run(signupPageLoad, { url, data: { emailEnabled: true } })).toEqual({
			emailEnabled: true,
			redirectTo: '/join/abc'
		});
	});
});

describe('page de confirmation', () => {
	it('envoie le token dans le corps de la requête, jamais dans une URL', async () => {
		const event = fakeEvent({ token: 'TOKEN' }, () => new Response(null, { status: 204 }));
		expect(await run(confirmActions.default, event)).toEqual({ confirmed: true });
		expect(event.fetch).toHaveBeenCalledExactlyOnceWith(
			'/api/auth/email/confirm',
			expect.objectContaining({ method: 'POST', body: JSON.stringify({ token: 'TOKEN' }) })
		);
	});

	it.each([
		[400, 'INVALID_EMAIL_TOKEN', true],
		[409, 'EMAIL_TAKEN', true],
		[429, 'RATE_LIMITED', false],
		[500, 'INTERNAL_ERROR', false]
	])('sur un %i %s, nouvel essai inutile : %s', async (status, code, final) => {
		const event = fakeEvent({ token: 'T' }, () =>
			Response.json({ code, error: 'Refusé.' }, { status })
		);
		expect(await run(confirmActions.default, event)).toMatchObject({
			status,
			data: { final, error: expect.any(String) }
		});
	});

	it('survit à une panne', async () => {
		const event = fakeEvent({ token: 'T' }, () => Promise.reject(new Error('panne')));
		expect(await run(confirmActions.default, event)).toMatchObject({
			status: 503,
			data: { final: false }
		});
	});

	it("s'ouvre sans être connecté", async () => {
		const open = (path: string) =>
			run(rootLoad, { data: { user: null }, url: new URL(path, 'http://localhost') });
		expect(await open('/confirm-email')).toEqual({ user: null });
		await expect(open('/confirm-emails')).rejects.toMatchObject({ location: '/login' });
	});

	// La clé du cache serait l'URL de la requête, fragment et token compris.
	it('échappe au cache du service worker', async () => {
		const listeners: Record<string, (event: unknown) => void> = {};
		vi.stubGlobal('self', {
			location: { origin: 'http://localhost' },
			addEventListener: (type: string, listener: (event: unknown) => void) =>
				(listeners[type] = listener)
		});
		const cache = {
			match: vi.fn(async () => undefined),
			put: vi.fn(),
			keys: vi.fn(async () => [])
		};
		vi.stubGlobal('caches', { open: vi.fn(async () => cache), match: cache.match });
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => new Response('ok'))
		);
		// Chemin variable : sinon TypeScript applique à tous les tests les types du service worker.
		const worker = '../../src/service-worker.ts';
		await import(/* @vite-ignore */ worker);

		const visit = async (path: string) => {
			const respondWith = vi.fn();
			const request = { method: 'GET', mode: 'navigate', url: `http://localhost${path}` };
			listeners.fetch({ request, respondWith });
			await respondWith.mock.calls[0]?.[0];
			return respondWith.mock.calls.length;
		};
		expect(await visit('/song')).toBe(1);
		expect(await visit('/confirm-email#TOKEN')).toBe(0);
		expect(await visit('/confirm-email/__data.json')).toBe(0);
	});
});

describe('session', () => {
	it.each([true, false, undefined])("expose l'état de l'email aux pages : %s", async (hasEmail) => {
		const payload = Buffer.from(
			JSON.stringify({ user_id: 1, exp: Math.floor(Date.now() / 1000) + 1800 })
		);
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => Response.json({ username: 'zoe', has_email: hasEmail }))
		);
		const locals: { user?: { has_email?: boolean } } = {};
		const event = {
			url: new URL('http://localhost/'),
			cookies: {
				get: (name: string) =>
					name === 'jwt_token' ? `h.${payload.toString('base64url')}.s` : undefined
			},
			locals,
			getClientAddress: () => '127.0.0.1'
		};
		await handle({ event: event as never, resolve: async () => new Response() });
		expect(locals.user?.has_email).toBe(hasEmail);
	});
});

describe('validateEmail', () => {
	it.each(['zoe@exemple.fr', "Zoe.D+setly_1'x@sous.ex-emple.fr", 'a`b@exemple.fr'])(
		'accepte %s',
		(email) => {
			expect(validateEmail(email).success).toBe(true);
		}
	);
	it.each([
		'',
		'zoe',
		'zoe@exemple',
		'zoe@exemplexfr',
		'a b@exemple.fr',
		'zoé@exemple.fr',
		'zoe@exemple.fr\r\nBcc: x@y.fr',
		`${'a'.repeat(65)}@exemple.fr`
	])('refuse %j', (email) => {
		expect(validateEmail(email).success).toBe(false);
	});
});

it('les deux côtés lisent les mêmes variables', () => {
	const config = readFileSync('../backend/config/config.go', 'utf8');
	for (const name of VARIABLES) expect(config).toContain(`os.Getenv("${name}")`);
});
