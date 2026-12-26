// @vitest-environment node
import type { Cookies } from '@sveltejs/kit';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { env } from '$env/dynamic/private';
import { safeRedirect } from '../../src/lib/server/redirect';
import { actions as loginActions } from '../../src/routes/(auth)/login/+page.server';
import { actions as classicSignupActions } from '../../src/routes/(auth)/signup/+page.server';
import { actions as songActions } from '../../src/routes/(app)/song/[id]/edit/+page.server';
import {
	actions as signupActions,
	load as signupLoad
} from '../../src/routes/(auth)/signup/google/+page.server';
import { POST as start } from '../../src/routes/auth/google/+server';
import { GET as callback } from '../../src/routes/auth/google/callback/+server';
import { GET as proxy } from '../../src/routes/api/[...slug]/+server';

const SESSION = {
	token: 'jwt',
	refresh_token: 'refresh',
	bands: [{ id: 3 }, { id: 7 }],
	default_band_id: 7
};
const user = { id: 1, username: 'zoe', band_name: '', role: '' };

function cookieJar(initial: Record<string, unknown> = {}) {
	const values = new Map(
		Object.entries(initial).map(([name, value]) => [name, JSON.stringify(value)])
	);
	const options = new Map<string, Record<string, unknown>>();
	const deletedPaths = new Map<string, unknown>();
	const jar = {
		get: (name: string) => values.get(name),
		set: (name: string, value: string, opts: Record<string, unknown>) => {
			values.set(name, value);
			options.set(name, opts);
		},
		delete: (name: string, opts: Record<string, unknown>) => {
			values.delete(name);
			deletedPaths.set(name, opts.path);
		}
	};
	return { jar: jar as unknown as Cookies, values, options, deletedPaths };
}

type Overrides = {
	url?: string;
	cookies?: Cookies;
	fields?: Record<string, string>;
	response?: Response;
	locals?: unknown;
};

function fakeEvent({ url = '/', cookies, fields, response, locals = {} }: Overrides) {
	const fullUrl = new URL(url, 'http://localhost');
	return {
		url: fullUrl,
		cookies: cookies ?? cookieJar().jar,
		locals,
		request: new Request(fullUrl, { method: 'POST', body: new URLSearchParams(fields) }),
		fetch: vi.fn(async () => response ?? Response.json({}))
	};
}

/** Exécute un handler qui se termine par une redirection et retourne sa cible. */
async function redirectOf(handler: unknown, event: unknown): Promise<string> {
	try {
		await (handler as (event: unknown) => unknown)(event);
	} catch (thrown) {
		expect(thrown).toMatchObject({ status: 303 });
		return (thrown as { location: string }).location;
	}
	throw new Error('aucune redirection');
}

beforeEach(() => {
	env.GOOGLE_CLIENT_ID = 'id';
	env.GOOGLE_CLIENT_SECRET = 'secret';
	env.GOOGLE_REDIRECT_URL = 'http://localhost/auth/google/callback';
});
afterEach(() => {
	for (const name of Object.keys(env)) delete env[name];
});

describe('safeRedirect', () => {
	it.each(['/', '/join/abc', '/song?q=a#b'])('garde %s', (target) => {
		expect(safeRedirect(target, '/repli')).toBe(target);
	});

	it.each([
		'https://hote',
		'//hote',
		'/\\hote',
		'/\t/hote',
		'/..//hote',
		'hote',
		'javascript:alert(1)',
		'',
		null,
		undefined
	])('refuse %j', (target) => {
		expect(safeRedirect(target, '/repli')).toBe('/repli');
	});

	it.each(['//hote', '/\\hote'])('protège aussi la connexion par mot de passe (%s)', async (to) => {
		const url = `/login?redirectTo=${encodeURIComponent(to)}`;
		const event = fakeEvent({ url, fields: { username: 'a' }, response: Response.json(SESSION) });
		expect(await redirectOf(loginActions.default, event)).toBe('/');
	});

	it.each(['//hote', '/\\hote'])("protège l'inscription (%s)", async (to) => {
		const url = `/signup?redirectTo=${encodeURIComponent(to)}`;
		const fields = { username: 'testuser', password: 'Password123!' };
		const event = fakeEvent({ url, fields, response: Response.json(SESSION) });
		expect(await redirectOf(classicSignupActions.default, event)).toBe('/dashboard');
	});

	it.each([
		['//hote', '/song'],
		['/\\hote', '/song'],
		['', '/song'],
		['/setlist/3', '/setlist/3']
	])("protège la modification d'une chanson (%s)", async (from, expected) => {
		const event = { ...fakeEvent({ fields: { title: 'T', from } }), params: { id: '1' } };
		expect(await redirectOf(songActions.default, event)).toBe(expected);
	});
});

describe('départ vers Google', () => {
	const started = () =>
		Response.json({ authorization_url: 'https://google.test/auth', state: 'S' }, { status: 201 });

	it('lie le state au navigateur, au-delà des 10 minutes du serveur', async () => {
		const { jar, values, options } = cookieJar();
		const fields = { from: '/signup', redirectTo: '/join/abc' };
		const event = fakeEvent({ cookies: jar, fields, response: started() });

		expect(await redirectOf(start, event)).toBe('https://google.test/auth');
		expect(event.fetch).toHaveBeenCalledWith('/api/auth/google/start', { method: 'POST' });
		expect(JSON.parse(values.get('google_oauth')!)).toEqual({
			state: 'S',
			mode: 'login',
			from: '/signup',
			redirectTo: '/join/abc'
		});
		expect(options.get('google_oauth')).toMatchObject({
			httpOnly: true,
			sameSite: 'lax',
			maxAge: 3600,
			path: '/auth/google'
		});
	});

	it('demande une liaison pour le compte connecté, avec son mot de passe', async () => {
		const fields = { mode: 'link', current_password: 'secret', from: '/join/abc' };
		const { jar, values } = cookieJar();
		const event = fakeEvent({ cookies: jar, fields, response: started(), locals: { user } });
		await redirectOf(start, event);
		expect(event.fetch).toHaveBeenCalledWith(
			'/api/user/identities/google/start',
			expect.objectContaining({
				method: 'POST',
				body: JSON.stringify({ current_password: 'secret' })
			})
		);
		const pending = values.get('google_oauth')!;
		expect(JSON.parse(pending)).toMatchObject({ mode: 'link', from: '/settings/account' });
		expect(pending).not.toContain('secret');
	});

	it.each([
		['WRONG_CURRENT_PASSWORD', 401, 'password'],
		['RATE_LIMITED', 429, 'rate']
	])('ne part pas vers Google sur %s', async (code, status, message) => {
		const { jar, values } = cookieJar();
		const response = Response.json({ code }, { status });
		const fields = { mode: 'link', current_password: 'faux' };
		const event = fakeEvent({ cookies: jar, fields, response, locals: { user } });
		expect(await redirectOf(start, event)).toBe(`/settings/account?google=${message}`);
		expect(values.size).toBe(0);
	});

	it('refuse une liaison sans connexion', async () => {
		const event = fakeEvent({ fields: { mode: 'link' } });
		expect(await redirectOf(start, event)).toBe('/login?google=session');
		expect(event.fetch).not.toHaveBeenCalled();
	});

	it('mène à la connexion quand la session date d\'avant un changement de mot de passe', async () => {
		const response = Response.json({ code: 'SESSION_OUTDATED' }, { status: 401 });
		const event = fakeEvent({ fields: { mode: 'link' }, locals: { user }, response });
		expect(await redirectOf(start, event)).toBe('/login?google=session');
	});

	it('revient à la page de départ quand Google est indisponible', async () => {
		const { jar, values } = cookieJar();
		const response = Response.json({ code: 'SERVICE_UNAVAILABLE' }, { status: 503 });
		const event = fakeEvent({ cookies: jar, fields: { from: '/join/abc' }, response });
		expect(await redirectOf(start, event)).toBe('/join/abc?google=unavailable');
		expect(values.size).toBe(0);
	});

	it('demande une confirmation pour une action', async () => {
		const { jar, values } = cookieJar();
		const fields = { mode: 'confirm', action: 'passkey', from: '/join/abc' };
		const event = fakeEvent({ cookies: jar, fields, response: started(), locals: { user } });
		expect(await redirectOf(start, event)).toBe('https://google.test/auth');
		expect(event.fetch).toHaveBeenCalledWith(
			'/api/user/identities/google/confirm/start',
			expect.objectContaining({ body: '{"action":"passkey"}' })
		);
		expect(JSON.parse(values.get('google_oauth')!)).toMatchObject({
			mode: 'confirm',
			action: 'passkey',
			from: '/settings/account'
		});
	});

	it('refuse une confirmation sans action connue, ou sans connexion', async () => {
		for (const action of ['', 'autre', 'toString']) {
			const event = fakeEvent({ fields: { mode: 'confirm', action }, locals: { user } });
			await expect(start(event as never)).rejects.toMatchObject({ status: 400 });
			expect(event.fetch).not.toHaveBeenCalled();
		}
		const event = fakeEvent({ fields: { mode: 'confirm', action: 'email' } });
		expect(await redirectOf(start, event)).toBe('/login?google=session');
	});

	it.each([
		['RATE_LIMITED', 429, '/settings/account?google=rate&action=email#email'],
		['SESSION_OUTDATED', 401, '/login?google=session']
	])('confirmation impossible : %s', async (code, status, expected) => {
		const response = Response.json({ code }, { status });
		const fields = { mode: 'confirm', action: 'email' };
		expect(await redirectOf(start, fakeEvent({ fields, response, locals: { user } }))).toBe(expected);
	});

	it.each(['GOOGLE_CLIENT_ID', 'GOOGLE_CLIENT_SECRET', 'GOOGLE_REDIRECT_URL'])(
		'répond 404 sans %s',
		async (name) => {
			env[name] = '';
			await expect(start(fakeEvent({}) as never)).rejects.toMatchObject({ status: 404 });
			await expect(callback(fakeEvent({}) as never)).rejects.toMatchObject({ status: 404 });
		}
	);
});

describe('retour de Google', () => {
	const login = { state: 'S', mode: 'login', from: '/signup', redirectTo: '/join/abc' };
	const link = { state: 'S', mode: 'link', from: '/settings/account', redirectTo: '/' };
	const url = '/auth/google/callback?code=C&state=S';

	it.each([
		['cookie absent', {}, url, '/login?google=state'],
		[
			'state différent',
			{ google_oauth: login },
			'/auth/google/callback?code=C&state=autre',
			'/login?google=state&redirectTo=%2Fjoin%2Fabc'
		],
		[
			'state absent',
			{ google_oauth: login },
			'/auth/google/callback?code=C',
			'/login?google=state&redirectTo=%2Fjoin%2Fabc'
		],
		[
			'state vide des deux côtés',
			{ google_oauth: { ...login, state: '', redirectTo: '/' } },
			'/auth/google/callback?code=C&state=',
			'/login?google=state'
		]
	])('refuse sans appeler le backend : %s', async (_name, initial, target, expected) => {
		const { jar, values } = cookieJar(initial);
		const event = fakeEvent({ url: target, cookies: jar });
		expect(await redirectOf(callback, event)).toBe(expected);
		expect(event.fetch).not.toHaveBeenCalled();
		expect(values.size).toBe(0);
	});

	it('ouvre une session identique à celle du login', async () => {
		const viaGoogle = cookieJar({ google_oauth: login });
		const event = fakeEvent({ url, cookies: viaGoogle.jar, response: Response.json(SESSION) });
		expect(await redirectOf(callback, event)).toBe('/join/abc');

		const viaPassword = cookieJar();
		const response = Response.json(SESSION);
		await redirectOf(
			loginActions.default,
			fakeEvent({ cookies: viaPassword.jar, fields: { username: 'a' }, response })
		);
		expect(viaGoogle.values).toEqual(viaPassword.values);
		expect(viaGoogle.options).toEqual(viaPassword.options);
		expect(viaGoogle.values.get('active_band_id')).toBe('7');
	});

	it('garde le signup_token dans un cookie httpOnly', async () => {
		const { jar, values, options, deletedPaths } = cookieJar({ google_oauth: login });
		const response = Response.json(
			{ signup_required: true, signup_token: 'T', suggested_username: 'Zoe' },
			{ status: 201 }
		);
		expect(await redirectOf(callback, fakeEvent({ url, cookies: jar, response }))).toBe(
			'/signup/google'
		);
		expect(deletedPaths.get('google_oauth')).toBe('/auth/google');
		expect(options.get('google_signup')).toMatchObject({
			httpOnly: true,
			maxAge: 3600,
			path: '/signup/google'
		});
		expect(values.has('jwt_token')).toBe(false);
		expect(await (signupLoad as (event: unknown) => unknown)({ cookies: jar })).toEqual({
			suggestedUsername: 'Zoe'
		});
	});

	it("revient à la page de départ après un refus, avec l'invitation", async () => {
		const target = '/auth/google/callback?error=access_denied&state=S';
		const event = fakeEvent({ url: target, cookies: cookieJar({ google_oauth: login }).jar });
		expect(await redirectOf(callback, event)).toBe(
			'/signup?google=denied&redirectTo=%2Fjoin%2Fabc'
		);
		expect(event.fetch).not.toHaveBeenCalled();
	});

	it.each([
		['login', login, {}, '/login?google=state&redirectTo=%2Fjoin%2Fabc'],
		['liaison', link, { user }, '/settings/account?google=state']
	])("garde la destination quand l'état a expiré côté serveur (%s)", async (...args) => {
		const [, pending, locals, expected] = args;
		const { jar } = cookieJar({ google_oauth: pending });
		const response = Response.json({ code: 'INVALID_OAUTH_STATE' }, { status: 400 });
		expect(await redirectOf(callback, fakeEvent({ url, cookies: jar, response, locals }))).toBe(
			expected
		);
	});

	it('ignore une destination externe', async () => {
		const { jar } = cookieJar({ google_oauth: { ...login, redirectTo: '//hote' } });
		const event = fakeEvent({ url, cookies: jar, response: Response.json(SESSION) });
		expect(await redirectOf(callback, event)).toBe('/');
	});

	it.each([
		['liée', null, 204, '/settings/account?google=linked'],
		['prise', 'IDENTITY_TAKEN', 409, '/settings/account?google=taken'],
		['en double', 'PROVIDER_ALREADY_LINKED', 409, '/settings/account?google=already'],
		['autre compte', 'FORBIDDEN', 403, '/settings/account?google=account'],
		['déconnecté', 'UNAUTHORIZED', 401, '/login?google=session'],
		['mot de passe changé', 'SESSION_OUTDATED', 401, '/login?google=session'],
		['panne', 'SERVICE_UNAVAILABLE', 503, '/settings/account?google=unavailable']
	])('liaison %s', async (_name, code, status, expected) => {
		const { jar, values } = cookieJar({ google_oauth: link });
		const response = new Response(code && JSON.stringify({ code }), { status });
		const event = fakeEvent({ url, cookies: jar, response, locals: { user } });
		expect(await redirectOf(callback, event)).toBe(expected);
		expect(event.fetch).toHaveBeenCalledWith('/api/user/identities/google', expect.anything());
		expect(values.size).toBe(0);
	});
});

describe('retour de Google après une confirmation', () => {
	const confirm = { state: 'S', mode: 'confirm', action: 'password', from: '/settings/account', redirectTo: '/' };
	const url = '/auth/google/callback?code=C&state=S';

	it('garde le token dans un cookie httpOnly de 10 minutes', async () => {
		const { jar, values, options } = cookieJar({ google_oauth: confirm });
		const response = Response.json({ confirmation_token: 'T' }, { status: 201 });
		const event = fakeEvent({ url, cookies: jar, response, locals: { user } });
		expect(await redirectOf(callback, event)).toBe('/settings/account#password');
		expect(event.fetch).toHaveBeenCalledWith(
			'/api/user/identities/google/confirm',
			expect.anything()
		);
		expect(JSON.parse(values.get('google_confirmation')!)).toEqual({ action: 'password', token: 'T' });
		expect(options.get('google_confirmation')).toMatchObject({ httpOnly: true, sameSite: 'lax', maxAge: 600 });
		expect(values.has('jwt_token')).toBe(false);
	});

	it.each([
		['OTHER_GOOGLE_ACCOUNT', 403, '/settings/account?google=other&action=password#password'],
		['FORBIDDEN', 403, '/settings/account?google=account&action=password#password'],
		['INVALID_OAUTH_STATE', 400, '/settings/account?google=state&action=password#password'],
		['UNAUTHORIZED', 401, '/login?google=session']
	])('refus : %s', async (code, status, expected) => {
		const { jar, values } = cookieJar({ google_oauth: confirm });
		const response = Response.json({ code }, { status });
		expect(await redirectOf(callback, fakeEvent({ url, cookies: jar, response, locals: { user } }))).toBe(
			expected
		);
		expect(values.size).toBe(0);
	});

	it('annulation chez Google', async () => {
		const { jar } = cookieJar({ google_oauth: confirm });
		const target = '/auth/google/callback?error=access_denied&state=S';
		expect(await redirectOf(callback, fakeEvent({ url: target, cookies: jar, locals: { user } }))).toBe(
			'/settings/account?google=denied&action=password#password'
		);
	});
});

describe("choix du nom d'utilisateur", () => {
	const pending = { token: 'T', suggestedUsername: 'Zoe', redirectTo: '/join/abc' };
	const submit = (jar: Cookies, username: string, response?: Response) =>
		fakeEvent({ cookies: jar, fields: { username }, response });

	it('crée le compte puis revient sur la destination', async () => {
		const { jar, values, deletedPaths } = cookieJar({ google_signup: pending });
		const event = submit(jar, 'zoe', Response.json({ ...SESSION, bands: [] }, { status: 201 }));
		expect(await redirectOf(signupActions.default, event)).toBe('/join/abc');
		expect(event.fetch).toHaveBeenCalledWith(
			'/api/auth/google/complete-signup',
			expect.objectContaining({ body: JSON.stringify({ signup_token: 'T', username: 'zoe' }) })
		);
		expect([...values.keys()]).toEqual(['jwt_token', 'refresh_token']);
		expect(deletedPaths.get('google_signup')).toBe('/signup/google');
	});

	it.each([
		['invalide', 'a b', undefined, 400],
		['pris', 'zoe', Response.json({ code: 'USERNAME_TAKEN', error: 'Pris' }, { status: 409 }), 409]
	])(
		'garde la saisie et le token quand le nom est %s',
		async (_name, username, response, status) => {
			const { jar, values } = cookieJar({ google_signup: pending });
			const result = await signupActions.default(submit(jar, username, response) as never);
			expect(result).toMatchObject({ status, data: { username, error: expect.any(String) } });
			expect(JSON.stringify(result)).not.toContain('"T"');
			expect(values.has('google_signup')).toBe(true);
		}
	);

	it.each([
		['INVALID_SIGNUP_TOKEN', 400, 'expired'],
		['IDENTITY_TAKEN', 409, 'exists']
	])('abandonne sur %s', async (code, status, message) => {
		const { jar, values } = cookieJar({ google_signup: pending });
		const event = submit(jar, 'zoe', Response.json({ code }, { status }));
		expect(await redirectOf(signupActions.default, event)).toBe(
			`/login?google=${message}&redirectTo=%2Fjoin%2Fabc`
		);
		expect(values.size).toBe(0);
	});
});

describe('proxy', () => {
	const backend = vi.fn<typeof fetch>(async () => Response.json({}));
	// Comme SvelteKit : `slug` est le chemin brut, décodé une fois.
	const send = (path: string, isSubRequest: boolean) => {
		const event = {
			request: new Request(`http://localhost/api/${path}`),
			params: { slug: decodeURIComponent(path.split('?')[0]) },
			locals: {},
			getClientAddress: () => '203.0.113.1',
			isSubRequest
		};
		return proxy(event as never);
	};

	beforeEach(() => {
		backend.mockClear();
		vi.stubGlobal('fetch', backend);
	});
	afterEach(() => vi.unstubAllGlobals());

	it.each([
		'auth/google/start',
		'auth/google/callback',
		'user/identities/google',
		'user/identities/google/start',
		'user/password',
		'auth/passkey/begin',
		'auth/passkey/finish',
		'auth%2F%2Fpasskey/finish',
		'user/passkeys',
		'auth/password/reset',
		'auth/password/forgot',
		'user/passkeys/3',
		'user/passkeys/register/begin',
		'x%2F..%2Fauth/google/start',
		'x%2F%252e%252e%2Fauth/google/start',
		'auth%5Cgoogle%5Cstart',
		'auth%2F%2Fgoogle/start',
		'auth/g%256Fogle/start',
		'auth%252Fgoogle/start',
		'auth/goo%09gle/start',
		'auth/google/start%23'
	])('ne relaie pas %s au navigateur', async (path) => {
		await expect(send(path, false)).rejects.toMatchObject({ status: 404 });
		expect(backend).not.toHaveBeenCalled();
	});

	it.each([
		'auth/google/start',
		'user/identities/google',
		'user/password',
		'auth/passkey/finish',
		'user/passkeys/3'
	])(
		'relaie %s aux routes serveur',
		async (path) => {
			expect((await send(path, true)).status).toBe(200);
			expect(String(backend.mock.calls[0][0])).toBe(`http://backend:8089/api/${path}`);
		}
	);

	it.each([
		['JWT antérieur au changement de mot de passe', 'SESSION_OUTDATED', 'jwt', 1],
		['autre 401', 'UNAUTHORIZED', 'jwt', 0],
		['JWT fourni par l\'appelant', 'SESSION_OUTDATED', null, 0]
	])('%s : retire le cookie du JWT %#', async (_name, code, token, removals) => {
		backend.mockResolvedValueOnce(Response.json({ code }, { status: 401 }));
		const cookies = { delete: vi.fn() };
		const response = await proxy({
			request: new Request('http://localhost/api/user/api-tokens'),
			params: { slug: 'user/api-tokens' },
			locals: { token },
			cookies,
			getClientAddress: () => '203.0.113.1',
			isSubRequest: false
		} as never);
		expect(response.status).toBe(401);
		expect(await response.json()).toEqual({ code });
		expect(cookies.delete.mock.calls).toEqual(
			removals ? [['jwt_token', { path: '/' }]] : []
		);
	});

	it.each(['x%2F..%2Fsong', '%2e%2e%2Fsong', 'song%5C1', 'song/%25zz'])(
		'refuse le chemin ambigu %s, même en interne',
		async (path) => {
			await expect(send(path, true)).rejects.toMatchObject({ status: 404 });
			expect(backend).not.toHaveBeenCalled();
		}
	);

	it.each([
		'song?q=a%2Fb&x=..',
		'user/identities',
		'invitations/a.b-c_d',
		'auth/login',
		'song/a..b'
	])('relaie toujours %s', async (path) => {
		expect((await send(path, false)).status).toBe(200);
		expect(String(backend.mock.calls[0][0])).toBe(`http://backend:8089/api/${path}`);
	});
});
