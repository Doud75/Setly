// @vitest-environment node
import { describe, expect, it, vi } from 'vitest';
import { actions as loginActions } from '../../src/routes/(auth)/login/+page.server';
import { actions as signupActions } from '../../src/routes/(auth)/signup/+page.server';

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
});
