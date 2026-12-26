// @vitest-environment node
import { describe, expect, it, vi } from 'vitest';
import { load as rootLoad } from '../../src/routes/+layout';
import { load as loginLoad } from '../../src/routes/(auth)/login/+page.server';
import { actions as forgot, load as forgotLoad } from '../../src/routes/(auth)/forgot-password/+page.server';
import { actions as reset, load as resetLoad } from '../../src/routes/(public)/reset-password/+page.server';

const SESSION = { token: 'jwt', refresh_token: 'refresh', bands: [{ id: 3 }, { id: 7 }], default_band_id: 7 };

function fakeEvent(
	fields: Record<string, string> = {},
	respond: () => Response | Promise<Response> = () => Response.json({})
) {
	const cookies = new Map<string, string>();
	return {
		values: cookies,
		cookies: {
			set: (name: string, value: string) => void cookies.set(name, value),
			delete: (name: string) => void cookies.delete(name)
		},
		setHeaders: vi.fn(),
		request: new Request('http://localhost/', { method: 'POST', body: new URLSearchParams(fields) }),
		fetch: vi.fn<(input: string, init?: RequestInit) => Promise<Response>>(async () => respond())
	};
}

const run = async (handler: unknown, event: unknown) => (handler as (event: unknown) => unknown)(event);
const refusal = (status: number, code: string) => () => Response.json({ code, error: 'Refusé.' }, { status });
const down = () => Promise.reject(new Error('panne'));

describe('accès', () => {
	it.each([true, false])('le lien suit les emails activés : %s', async (email) => {
		const event = fakeEvent({}, () => Response.json({ email, passkey: false }));
		expect(await run(loginLoad, event)).toEqual({ passkeyEnabled: false, emailEnabled: email });
		expect(await run(resetLoad, event)).toEqual({ canRequestLink: email });
		if (email) await run(forgotLoad, event);
		else await expect(run(forgotLoad, event)).rejects.toMatchObject({ status: 404 });
	});

	it("les pages s'ouvrent sans être connecté", async () => {
		for (const path of ['/forgot-password', '/reset-password']) {
			const event = { data: { user: null }, url: new URL(path, 'http://localhost') };
			expect(await run(rootLoad, event)).toEqual({ user: null });
		}
	});

	it("la page du lien n'envoie pas de referrer, même si le backend ne répond pas", async () => {
		const event = fakeEvent({}, down);
		expect(await run(resetLoad, event)).toEqual({ canRequestLink: false });
		expect(event.setHeaders).toHaveBeenCalledWith(
			expect.objectContaining({ 'Referrer-Policy': 'no-referrer' })
		);
	});
});

describe('demande de lien', () => {
	it('transmet la saisie', async () => {
		const event = fakeEvent({ identifier: ' zoe ' }, () => new Response(null, { status: 204 }));
		expect(await run(forgot.default, event)).toEqual({ requested: true });
		expect(event.fetch).toHaveBeenCalledExactlyOnceWith(
			'/api/auth/password/forgot',
			expect.objectContaining({ body: '{"identifier":"zoe"}' })
		);
	});

	it('refuse une saisie vide sans appeler le backend', async () => {
		const event = fakeEvent({ identifier: ' ' });
		expect(await run(forgot.default, event)).toMatchObject({ status: 400 });
		expect(event.fetch).not.toHaveBeenCalled();
	});

	it.each([
		['limite', refusal(429, 'RATE_LIMITED'), 429, 'Trop de demandes'],
		['panne', down, 503, 'Impossible']
	])('%s : garde la saisie', async (_name, respond, status, message) => {
		expect(await run(forgot.default, fakeEvent({ identifier: 'zoe' }, respond))).toMatchObject({
			status,
			data: { identifier: 'zoe', error: expect.stringContaining(message) }
		});
	});
});

describe('nouveau mot de passe', () => {
	const fields = { token: 'TOKEN', new_password: 'Password123!', confirm_password: 'Password123!' };

	it('connecte cet appareil', async () => {
		const event = fakeEvent(fields, () => Response.json(SESSION));
		await expect(run(reset.default, event)).rejects.toMatchObject({ status: 303, location: '/' });
		expect(event.fetch).toHaveBeenCalledExactlyOnceWith(
			'/api/auth/password/reset',
			expect.objectContaining({ body: '{"token":"TOKEN","new_password":"Password123!"}' })
		);
		expect(event.values.get('jwt_token')).toBe('jwt');
		expect(event.values.get('active_band_id')).toBe('7');
	});

	it('réponse illisible : le mot de passe a changé, il faut se connecter', async () => {
		const event = fakeEvent(fields, () => new Response('<html>'));
		await expect(run(reset.default, event)).rejects.toMatchObject({ location: '/login?password=changed' });
	});

	it.each([
		['différents', { confirm_password: 'Autre123!' }],
		['trop faible', { new_password: 'court', confirm_password: 'court' }]
	])('%s : ne consomme pas le lien', async (_name, changed) => {
		const event = fakeEvent({ ...fields, ...changed });
		expect(await run(reset.default, event)).toMatchObject({ status: 400, data: { final: false } });
		expect(event.fetch).not.toHaveBeenCalled();
	});

	it.each([
		['lien refusé', refusal(400, 'INVALID_PASSWORD_RESET'), 400, true],
		['mot de passe refusé', refusal(400, 'VALIDATION_FAILED'), 400, false],
		['limite', refusal(429, 'RATE_LIMITED'), 429, false],
		['panne', down, 503, false]
	])('%s', async (_name, respond, status, final) => {
		const event = fakeEvent(fields, respond);
		const result = await run(reset.default, event);
		expect(result).toMatchObject({ status, data: { final, error: expect.any(String) } });
		expect(JSON.stringify(result)).not.toContain('TOKEN');
		expect(event.values.size).toBe(0);
	});
});
