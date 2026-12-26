import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { actions, load } from '../../src/routes/(app)/settings/account/+page.server';

type Handler = (event: unknown) => Promise<unknown>;
type FakeFetch = (url: string, init?: RequestInit) => Promise<Response>;

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });

function cookieJar(values: Record<string, string> = {}) {
    return {
        values,
        get: (name: string) => values[name],
        set: (name: string, value: string) => void (values[name] = value),
        delete: (name: string) => void delete values[name]
    };
}

function run(handler: unknown, fetch: FakeFetch, fields: Record<string, string> = {}, cookies = cookieJar()) {
    const formData = new FormData();
    for (const [name, value] of Object.entries(fields)) formData.set(name, value);
    return (handler as Handler)({
        fetch,
        cookies,
        url: new URL('http://localhost/settings/account'),
        locals: { user: { id: 1 } },
        request: { formData: async () => formData }
    });
}

beforeEach(() => {
    vi.spyOn(console, 'error').mockImplementation(() => {});
});
afterEach(() => {
    vi.restoreAllMocks();
});

describe('load', () => {
    it('returns the tokens', async () => {
        expect(await run(load, async () => json(200, [{ id: 1 }]))).toMatchObject({ apiTokens: [{ id: 1 }] });
    });

    it('returns the login methods, without depending on the tokens', async () => {
        const methods = { has_password: false, identities: [] };
        const fetch: FakeFetch = async (url) =>
            url === '/api/user/identities' ? json(200, methods) : json(500, { error: 'x' });
        expect(await run(load, fetch)).toEqual({
            apiTokens: null,
            loginMethods: methods,
            googleEnabled: false,
            confirmedAction: null,
            emailStatus: null,
            emailEnabled: false,
            passkeyEnabled: true,
            passkeys: null
        });
    });

    it('returns null when the list responds with an error', async () => {
        expect(await run(load, async () => json(500, { error: 'x' }))).toMatchObject({ apiTokens: null, loginMethods: null });
    });

    it('returns null when the request is rejected', async () => {
        expect(await run(load, () => Promise.reject(new Error('down')))).toMatchObject({ apiTokens: null, loginMethods: null });
    });
});

describe('createToken', () => {
    const fields = { token_name: 'script', scopes: 'songs:read' };

    it.each([
        ['90', 90],
        ['never', null]
    ])('sends expires_in_days for %s', async (expiration, expected) => {
        const fetch = vi.fn<FakeFetch>(async () => json(201, { id: 1, token: 'setly_x' }));
        const result = await run(actions.createToken, fetch, { ...fields, expiration });

        expect(result).toEqual({ createdToken: { id: 1, token: 'setly_x' } });
        expect(JSON.parse(String(fetch.mock.calls[0][1]?.body))).toEqual({
            name: 'script',
            scopes: ['songs:read'],
            expires_in_days: expected
        });
    });

    it.each<[string, FakeFetch]>([
        ['rejected request', () => Promise.reject(new Error('down'))],
        ['invalid JSON body', async () => new Response('<html>', { status: 201 })]
    ])('fails with its own error on %s', async (_, fetch) => {
        expect(await run(actions.createToken, fetch, { ...fields, expiration: '90' })).toMatchObject({
            status: 500,
            data: { tokenError: 'Impossible de créer le token.' }
        });
    });
});

describe('revokeToken', () => {
    it.each([204, 404])('succeeds on %i', async (status) => {
        const result = await run(actions.revokeToken, async () => new Response(null, { status }), { token_id: '3' });
        expect(result).toEqual({ revokedTokenId: 3 });
    });

    it.each<[string, FakeFetch]>([
        ['500', async () => new Response('<html>', { status: 500 })],
        ['rejected request', () => Promise.reject(new Error('down'))]
    ])('fails with its own error on %s', async (_, fetch) => {
        expect(await run(actions.revokeToken, fetch, { token_id: '3' })).toMatchObject({
            status: 500,
            data: { revokeError: 'Impossible de révoquer le token.' }
        });
    });
});

describe.each([
    ['changePassword', actions.changePassword, { current_password: 'OldPassword1!' }],
    ['setPassword', actions.setPassword, {}]
])('%s session', (_, action, current) => {
    const fields = { ...current, new_password: 'Password123!', confirm_password: 'Password123!' };
    const session = {
        token: 'new-jwt',
        refresh_token: 'new-refresh',
        bands: [{ id: 3 }, { id: 7 }],
        default_band_id: 3
    };
    const loggedIn = (activeBandId = '7') =>
        cookieJar({ jwt_token: 'jwt', refresh_token: 'refresh', user_bands: '[]', active_band_id: activeBandId });

    it('sends the refresh token, then installs the new session and keeps the active band', async () => {
        const fetch = vi.fn<FakeFetch>(async () => json(200, { message: 'ok', session }));
        const cookies = loggedIn();

        await expect(run(action, fetch, fields, cookies)).rejects.toMatchObject({ status: 303, location: '/' });
        expect(fetch.mock.calls[0][0]).toBe('/api/user/password');
        expect(JSON.parse(String(fetch.mock.calls[0][1]?.body))).toEqual({
            ...current,
            new_password: 'Password123!',
            refresh_token: 'refresh'
        });
        expect(cookies.values).toEqual({
            jwt_token: 'new-jwt',
            refresh_token: 'new-refresh',
            user_bands: '[{"id":3},{"id":7}]',
            active_band_id: '7'
        });
    });

    it('falls back to the default band when the active one is gone', async () => {
        const cookies = loggedIn('9');
        await expect(run(action, async () => json(200, { session }), fields, cookies)).rejects.toMatchObject({
            location: '/'
        });
        expect(cookies.values.active_band_id).toBe('3');
    });

    it.each([
        ['no session', () => json(200, { message: 'ok', session: null })],
        ['an unreadable body', () => new Response('<html>', { status: 200 })]
    ])('logs out with a success message on %s', async (_name, respond) => {
        const cookies = loggedIn();
        await expect(run(action, async () => respond(), fields, cookies)).rejects.toMatchObject({
            status: 303,
            location: '/login?password=changed'
        });
        expect(cookies.values).toEqual({});
    });

    it('keeps the cookies when the backend refuses', async () => {
        const cookies = loggedIn();
        const before = { ...cookies.values };
        const result = await run(action, async () => json(400, { error: 'refusé' }), fields, cookies);
        expect(result).toMatchObject({ status: 400, data: { error: 'refusé' } });
        expect(cookies.values).toEqual(before);
    });
});

describe('setPassword', () => {
    const fields = { new_password: 'Password123!', confirm_password: 'Password123!' };

    it('explains that a password already exists', async () => {
        const result = await run(actions.setPassword, async () => json(401, { code: 'WRONG_CURRENT_PASSWORD' }), fields);
        expect(result).toMatchObject({ status: 409 });
    });
});

describe('unlinkGoogle', () => {
    it.each([
        [204, null],
        [404, { code: 'NOT_FOUND' }]
    ])('succeeds on %i', async (status, body) => {
        const response = new Response(body && JSON.stringify(body), { status });
        const fetch = vi.fn<FakeFetch>(async () => response);
        expect(await run(actions.unlinkGoogle, fetch, { current_password: 'secret' })).toEqual({ googleUnlinked: true });
        expect(JSON.parse(String(fetch.mock.calls[0][1]?.body))).toEqual({ current_password: 'secret' });
    });

    it('reports a wrong password', async () => {
        const response = json(401, { code: 'WRONG_CURRENT_PASSWORD', error: 'Le mot de passe actuel est incorrect.' });
        expect(await run(actions.unlinkGoogle, async () => response)).toMatchObject({
            status: 401,
            data: { unlinkError: 'Le mot de passe actuel est incorrect.' }
        });
    });

    it('shows why the last login method is kept', async () => {
        const result = await run(actions.unlinkGoogle, async () => json(409, { error: 'Définissez un mot de passe' }));
        expect(result).toMatchObject({ status: 409, data: { unlinkError: 'Définissez un mot de passe' } });
    });
});

describe('confirmation par Google', () => {
    const jar = (action: string) =>
        cookieJar({ google_confirmation: JSON.stringify({ action, token: 'CONFIRMATION' }) });
    const passwords = { new_password: 'Password123!', confirm_password: 'Password123!' };
    const required = () => json(403, { code: 'GOOGLE_CONFIRMATION_REQUIRED', error: 'Confirmez.' });
    const bodyOf = (fetch: ReturnType<typeof vi.fn<FakeFetch>>) => JSON.parse(String(fetch.mock.calls[0][1]?.body));

    it("la page n'en connaît que l'action", async () => {
        const data = await run(load, async () => json(500, {}), {}, jar('email'));
        expect(data).toMatchObject({ confirmedAction: 'email' });
        expect(JSON.stringify(data)).not.toContain('CONFIRMATION');
    });

    it('définit le premier mot de passe avec elle, puis l’oublie', async () => {
        const cookies = jar('password');
        const fetch = vi.fn<FakeFetch>(async () => json(200, { session: null }));
        await expect(run(actions.setPassword, fetch, passwords, cookies)).rejects.toMatchObject({ status: 303 });
        expect(bodyOf(fetch)).toMatchObject({ new_password: 'Password123!', google_confirmation: 'CONFIRMATION' });
        expect(cookies.values).not.toHaveProperty('google_confirmation');
    });

    it('la garde quand le nouveau mot de passe est refusé', async () => {
        const cookies = jar('password');
        const refused = async () => json(400, { code: 'VALIDATION_FAILED', error: 'Trop court.' });
        expect(await run(actions.setPassword, refused, passwords, cookies)).toMatchObject({
            data: { error: 'Trop court.', confirmationNeeded: false }
        });
        expect(cookies.values).toHaveProperty('google_confirmation');
    });

    it.each([
        ['password', actions.setPassword, passwords],
        ['email', actions.saveEmail, { email: 'zoe@exemple.test' }]
    ])('redemande de confirmer après un refus (%s)', async (action, handler, fields) => {
        const cookies = jar(action);
        const fetch = vi.fn<FakeFetch>(async () => required());
        expect(await run(handler, fetch, fields, cookies)).toMatchObject({
            status: 403,
            data: { confirmationNeeded: true }
        });
        expect(bodyOf(fetch)).toHaveProperty('google_confirmation', 'CONFIRMATION');
        expect(cookies.values).not.toHaveProperty('google_confirmation');
    });

    it("n'utilise pas celle d'une autre action", async () => {
        const cookies = jar('passkey');
        const fetch = vi.fn<FakeFetch>(async () => json(201, { sent: true }));
        await run(actions.saveEmail, fetch, { email: 'zoe@exemple.test' }, cookies);
        expect(bodyOf(fetch)).not.toHaveProperty('google_confirmation');
        expect(cookies.values).toHaveProperty('google_confirmation');
    });
});
