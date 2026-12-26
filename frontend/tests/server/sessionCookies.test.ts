// @vitest-environment node
import { afterEach, describe, expect, it, vi } from 'vitest';
import { handle } from '../../src/hooks.server';
import { actions as loginActions } from '../../src/routes/(auth)/login/+page.server';
import { actions as signupActions } from '../../src/routes/(auth)/signup/+page.server';
import { actions as dashboardActions } from '../../src/routes/(app)/dashboard/+page.server';
import { actions as switchBandActions } from '../../src/routes/switch-band/+page.server';

const DAYS_180_IN_SECONDS = 15552000;

function fakeEvent(path: string) {
	const url = new URL(`http://localhost${path}`);
	const cookies = { get: vi.fn(), set: vi.fn(), delete: vi.fn() };
	const event = {
		url,
		cookies,
		request: new Request(url, {
			method: 'POST',
			body: new URLSearchParams({ username: 'testuser', password: 'Password123!' })
		}),
		fetch: vi.fn(async () =>
			Response.json({ token: 'jwt', refresh_token: 'refresh', bands: [], default_band_id: null })
		)
	};
	return { event, cookies };
}

describe('durée des cookies de session', () => {
	afterEach(() => vi.unstubAllGlobals());

	it.each([
		['login', '/login', loginActions],
		['signup', '/signup', signupActions]
	])('%s pose jwt_token et refresh_token pour 180 jours', async (_name, path, actions) => {
		const { event, cookies } = fakeEvent(path);

		// Une connexion réussie se termine par une redirection, que SvelteKit lève.
		await expect(actions.default(event as never)).rejects.toMatchObject({ status: 303 });

		const maxAge = expect.objectContaining({ maxAge: DAYS_180_IN_SECONDS });
		expect(cookies.set).toHaveBeenCalledWith('jwt_token', 'jwt', maxAge);
		expect(cookies.set).toHaveBeenCalledWith('refresh_token', 'refresh', maxAge);
	});

	it('le renouvellement repose tous les cookies pour 180 jours', async () => {
		const payload = Buffer.from(
			JSON.stringify({ user_id: 1, exp: Math.floor(Date.now() / 1000) + 1800 })
		).toString('base64url');
		const newToken = `header.${payload}.signature`;
		vi.stubGlobal(
			'fetch',
			vi.fn(async (input: string) =>
				input.endsWith('/auth/refresh')
					? Response.json({ token: newToken, refresh_token: 'new', bands: [{ id: 7 }] })
					: Response.json({ username: 'testuser' })
			)
		);
		const cookies = {
			get: (name: string) => (name === 'refresh_token' ? 'old' : undefined),
			set: vi.fn()
		};
		const event = {
			url: new URL('http://localhost/setlist'),
			cookies,
			locals: {},
			getClientAddress: () => '127.0.0.1'
		};

		await handle({ event: event as never, resolve: async () => new Response() });

		const maxAge = expect.objectContaining({ maxAge: DAYS_180_IN_SECONDS });
		expect(cookies.set).toHaveBeenCalledWith('jwt_token', newToken, maxAge);
		expect(cookies.set).toHaveBeenCalledWith('refresh_token', 'new', maxAge);
		expect(cookies.set).toHaveBeenCalledWith('user_bands', '[{"id":7}]', maxAge);
		expect(cookies.set).toHaveBeenCalledWith('active_band_id', '7', maxAge);
	});

	it("le cache de renouvellement ne prolonge pas l'accès au-delà d'un JWT", async () => {
		vi.useFakeTimers();
		try {
			const payload = Buffer.from(
				JSON.stringify({ user_id: 1, exp: Math.floor(Date.now() / 1000) + 1800 })
			).toString('base64url');
			// Un seul renouvellement réussit : le mot de passe change juste après.
			let refreshes = 0;
			vi.spyOn(console, 'error').mockImplementation(() => {});
			vi.stubGlobal(
				'fetch',
				vi.fn(async (input: string) => {
					if (!input.endsWith('/auth/refresh')) return Response.json({ username: 'testuser' });
					return refreshes++ === 0
						? Response.json({ token: `h.${payload}.s`, refresh_token: 'b2', bands: [] })
						: Response.json({ error: 'x' }, { status: 401 });
				})
			);
			const visit = async (cookies: Record<string, string>) => {
				const locals: { user?: unknown } = {};
				const event = {
					url: new URL('http://localhost/setlist'),
					cookies: {
						get: (name: string) => cookies[name],
						set: (name: string, value: string) => void (cookies[name] = value)
					},
					locals,
					getClientAddress: () => '127.0.0.1'
				};
				await handle({ event: event as never, resolve: async () => new Response() });
				return Boolean(locals.user);
			};

			const browser = { refresh_token: 'b1' };
			expect(await visit(browser)).toBe(true);
			vi.advanceTimersByTime(30_000);
			expect(await visit({ refresh_token: 'b1' })).toBe(true); // servi par le cache
			expect(refreshes).toBe(1);

			vi.advanceTimersByTime(1_800_000);
			expect(await visit(browser)).toBe(false);
			expect(await visit({ refresh_token: 'b1' })).toBe(false);
		} finally {
			vi.useRealTimers();
			vi.restoreAllMocks();
		}
	});

	it.each([
		['dashboard', dashboardActions.switchBand],
		['switch-band', switchBandActions.default]
	])('%s garde le groupe actif pour 180 jours', async (_name, action) => {
		const cookies = { get: vi.fn(), set: vi.fn() };
		const request = new Request('http://localhost/', {
			method: 'POST',
			body: new URLSearchParams({ bandId: '3', band_id: '3' })
		});

		await Promise.resolve(action({ cookies, request, url: new URL(request.url) } as never)).catch(
			(thrown) => expect(thrown).toMatchObject({ status: 303 })
		);

		expect(cookies.set).toHaveBeenCalledWith(
			'active_band_id',
			'3',
			expect.objectContaining({ maxAge: DAYS_180_IN_SECONDS })
		);
	});
});
