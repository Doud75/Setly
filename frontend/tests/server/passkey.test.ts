// @vitest-environment node
import type { Cookies } from '@sveltejs/kit';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { actions as loginActions, load as loginLoad } from '../../src/routes/(auth)/login/+page.server';
import {
	actions as accountActions,
	load as accountLoad
} from '../../src/routes/(app)/settings/account/+page.server';
import { POST as beginLogin } from '../../src/routes/auth/passkey/begin/+server';
import { POST as finishLogin } from '../../src/routes/auth/passkey/finish/+server';
import { POST as beginRegistration } from '../../src/routes/auth/passkey/register/begin/+server';
import { POST as finishRegistration } from '../../src/routes/auth/passkey/register/finish/+server';

const SESSION = {
	token: 'jwt',
	refresh_token: 'refresh',
	bands: [{ id: 3 }, { id: 7 }],
	default_band_id: 7
};
const credential = { id: 'C', response: {} };

function cookieJar(initial: Record<string, string> = {}) {
	const values = new Map(Object.entries(initial));
	const options = new Map<string, Record<string, unknown>>();
	const jar = {
		get: (name: string) => values.get(name),
		set: (name: string, value: string, opts: Record<string, unknown>) => {
			values.set(name, value);
			options.set(name, opts);
		},
		delete: (name: string) => values.delete(name)
	};
	return { jar: jar as unknown as Cookies, values, options };
}

function eventWith(body: unknown, response: Response, cookies = cookieJar().jar) {
	const fetch = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(async () => response);
	return {
		url: new URL('http://localhost/settings/account'),
		cookies,
		fetch,
		locals: { user: { id: 1 } },
		request: new Request('http://localhost/', { method: 'POST', body: JSON.stringify(body) })
	};
}

const call = (handler: unknown, event: unknown) =>
	(handler as (event: unknown) => Promise<Response>)(event);
const sentBody = (event: ReturnType<typeof eventWith>) =>
	JSON.parse(String(event.fetch.mock.calls[0][1]?.body));

beforeEach(() => void vi.spyOn(console, 'error').mockImplementation(() => {}));
afterEach(() => vi.restoreAllMocks());

describe('demande de challenge', () => {
	const started = () => Response.json({ token: 'TOKEN', options: { challenge: 'X' } }, { status: 201 });

	it.each([
		['connexion', beginLogin, 'passkey_login', '/api/auth/passkey/begin'],
		['ajout', beginRegistration, 'passkey_register', '/api/user/passkeys/register/begin']
	])('%s : garde le token hors de portée de la page', async (_name, handler, cookie, path) => {
		const { jar, values, options } = cookieJar();
		const event = eventWith({}, started(), jar);
		const body = await (await call(handler, event)).text();

		expect(event.fetch.mock.calls[0][0]).toBe(path);
		expect(JSON.parse(body)).toEqual({ options: { challenge: 'X' } });
		expect(body).not.toContain('TOKEN');
		expect(JSON.parse(values.get(cookie)!)).toBe('TOKEN');
		expect(options.get(cookie)).toMatchObject({
			httpOnly: true,
			sameSite: 'lax',
			path: '/auth/passkey'
		});
	});

	it("transmet le nom et le mot de passe pour l'ajout", async () => {
		const event = eventWith({ name: 'Mac', current_password: 'secret', autre: 1 }, started());
		await call(beginRegistration, event);
		expect(sentBody(event)).toEqual({ name: 'Mac', current_password: 'secret' });
	});

	describe('confirmation par Google', () => {
		const confirmed = (action: string) =>
			cookieJar({ google_confirmation: JSON.stringify({ action, token: 'CONFIRMATION' }) });

		it("la joint à l'ajout et l'oublie, sans la montrer à la page", async () => {
			const { jar, values } = confirmed('passkey');
			const event = eventWith({ name: 'Mac' }, started(), jar);
			const body = await (await call(beginRegistration, event)).text();
			expect(sentBody(event)).toEqual({
				name: 'Mac',
				current_password: '',
				google_confirmation: 'CONFIRMATION'
			});
			expect(body).not.toContain('CONFIRMATION');
			expect(values.has('google_confirmation')).toBe(false);
		});

		it("n'utilise pas celle d'une autre action", async () => {
			const { jar, values } = confirmed('email');
			const event = eventWith({}, started(), jar);
			await call(beginRegistration, event);
			expect(sentBody(event)).not.toHaveProperty('google_confirmation');
			expect(values.has('google_confirmation')).toBe(true);
		});

		it.each([
			['GOOGLE_CONFIRMATION_REQUIRED', 403, false],
			['SERVICE_UNAVAILABLE', 503, true]
		])('après %s', async (code, status, kept) => {
			const { jar, values } = confirmed('passkey');
			const response = Response.json({ code, error: 'x' }, { status });
			const answer = await call(beginRegistration, eventWith({}, response, jar));
			expect(await answer.json()).toEqual({ code, error: 'x' });
			expect(values.has('google_confirmation')).toBe(kept);
		});
	});

	it('mauvais mot de passe : retourne le refus, sans cookie', async () => {
		const { jar, values } = cookieJar();
		const refusal = { error: 'Mot de passe incorrect.', code: 'WRONG_CURRENT_PASSWORD' };
		const event = eventWith({}, Response.json(refusal, { status: 401 }), jar);
		const response = await call(beginRegistration, event);
		expect(response.status).toBe(401);
		expect(await response.json()).toEqual(refusal);
		expect(values.size).toBe(0);
	});
});

describe('connexion', () => {
	it('ouvre la même session que le mot de passe', async () => {
		const viaPasskey = cookieJar({ passkey_login: '"TOKEN"' });
		const event = eventWith(
			{ credential, redirectTo: '/join/abc' },
			Response.json(SESSION),
			viaPasskey.jar
		);
		const response = await call(finishLogin, event);
		const body = await response.text();
		expect(JSON.parse(body)).toEqual({ redirectTo: '/join/abc' });
		expect(event.fetch.mock.calls[0][0]).toBe('/api/auth/passkey/finish');
		expect(sentBody(event)).toEqual({ token: 'TOKEN', credential });

		const viaPassword = cookieJar();
		await expect(
			call(loginActions.default, {
				...eventWith({}, Response.json(SESSION), viaPassword.jar),
				request: new Request('http://localhost/login', {
					method: 'POST',
					body: new URLSearchParams({ username: 'zoe', password: 'x' })
				})
			})
		).rejects.toMatchObject({ status: 303 });
		expect(viaPasskey.values).toEqual(viaPassword.values);
		expect(viaPasskey.options).toEqual(viaPassword.options);
	});

	it.each(['//hote', 'https://hote', undefined, 3])('ignore la destination %j', async (redirectTo) => {
		const event = eventWith({ credential, redirectTo }, Response.json(SESSION));
		expect(await (await call(finishLogin, event)).json()).toEqual({ redirectTo: '/' });
	});

	it("n'accepte pas un token venu de la page : seul le cookie compte", async () => {
		const refusal = Response.json({ error: 'Refusé', code: 'PASSKEY_LOGIN_FAILED' }, { status: 401 });
		const event = eventWith({ credential, token: 'VOLE' }, refusal);
		expect((await call(finishLogin, event)).status).toBe(401);
		expect(sentBody(event).token).toBe('');
	});

	it.each([401, 503])("après un échec %i : ni session, ni token à rejouer", async (status) => {
		const { jar, values } = cookieJar({ passkey_login: '"TOKEN"' });
		const event = eventWith({ credential }, Response.json({ error: 'x' }, { status }), jar);
		expect((await call(finishLogin, event)).status).toBe(status);
		expect(values.size).toBe(0);
	});
});

it('ajout : retourne la passkey et consomme le token', async () => {
	const { jar, values } = cookieJar({ passkey_register: '"TOKEN"', passkey_login: '"AUTRE"' });
	const event = eventWith({ credential }, Response.json({ id: 1, name: 'Mac' }, { status: 201 }), jar);
	const response = await call(finishRegistration, event);
	expect(response.status).toBe(201);
	expect(await response.json()).toEqual({ id: 1, name: 'Mac' });
	expect(sentBody(event)).toEqual({ token: 'TOKEN', credential });
	expect([...values.keys()]).toEqual(['passkey_login']);
});

describe('activation', () => {
	it.each([
		[{ passkey: true }, 200, true],
		[{ passkey: false }, 200, false],
		[{}, 200, false],
		[{ passkey: true }, 503, false]
	])('page de connexion : %j (%i) donne %s', async (features, status, expected) => {
		const event = eventWith({}, Response.json(features, { status }));
		expect(await call(loginLoad, event)).toEqual({ passkeyEnabled: expected, emailEnabled: false });
	});

	it.each([
		[404, false, null],
		[200, true, []],
		[500, true, null]
	])('page du compte : %i', async (status, passkeyEnabled, passkeys) => {
		const event = eventWith({}, Response.json(null));
		event.fetch.mockImplementation(async () => Response.json([], { status }));
		expect(await call(accountLoad, event)).toMatchObject({ passkeyEnabled, passkeys });
	});
});

describe('gestion', () => {
	const submit = (action: unknown, fields: Record<string, string>, response: Response) => {
		const event = {
			...eventWith({}, response),
			request: new Request('http://localhost/', { method: 'POST', body: new URLSearchParams(fields) })
		};
		return { event, result: call(action, event) as Promise<unknown> };
	};

	it('renomme', async () => {
		const { event, result } = submit(
			accountActions.renamePasskey,
			{ passkey_id: '3', name: 'Mac' },
			new Response(null, { status: 204 })
		);
		expect(await result).toEqual({ passkeyMessage: 'La passkey est renommée.' });
		expect(event.fetch).toHaveBeenCalledWith(
			'/api/user/passkeys/3',
			expect.objectContaining({ method: 'PATCH', body: '{"name":"Mac"}' })
		);
	});

	it('supprime avec le mot de passe', async () => {
		const { event, result } = submit(
			accountActions.deletePasskey,
			{ passkey_id: '3', current_password: 'secret' },
			new Response(null, { status: 204 })
		);
		expect(await result).toMatchObject({ passkeyMessage: expect.stringContaining('supprimée') });
		expect(event.fetch).toHaveBeenCalledWith(
			'/api/user/passkeys/3',
			expect.objectContaining({ method: 'DELETE', body: '{"current_password":"secret"}' })
		);
	});

	it('considère une passkey déjà supprimée comme supprimée', async () => {
		const response = Response.json({ code: 'NOT_FOUND', error: 'x' }, { status: 404 });
		const { result } = submit(accountActions.deletePasskey, { passkey_id: '3' }, response);
		expect(await result).toHaveProperty('passkeyMessage');
	});

	it('montre le refus du dernier moyen de connexion', async () => {
		const response = Response.json({ code: 'LAST_LOGIN_METHOD', error: 'Dernier.' }, { status: 409 });
		const { result } = submit(accountActions.deletePasskey, { passkey_id: '3' }, response);
		expect(await result).toMatchObject({ status: 409, data: { passkeyError: 'Dernier.' } });
	});

	it.each(['', '0', '../password', '1.5'])("n'appelle pas le backend pour l'id %j", async (id) => {
		const { event, result } = submit(accountActions.deletePasskey, { passkey_id: id }, Response.json({}));
		expect(await result).toMatchObject({ status: 400 });
		expect(event.fetch).not.toHaveBeenCalled();
	});
});
