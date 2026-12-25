import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { actions, load } from '../../src/routes/(app)/settings/account/+page.server';

type Handler = (event: unknown) => Promise<unknown>;
type FakeFetch = (url: string, init?: RequestInit) => Promise<Response>;

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });

function run(handler: unknown, fetch: FakeFetch, fields: Record<string, string> = {}) {
    const formData = new FormData();
    for (const [name, value] of Object.entries(fields)) formData.set(name, value);
    return (handler as Handler)({ fetch, request: { formData: async () => formData } });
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
        expect(await run(load, fetch)).toEqual({ apiTokens: null, loginMethods: methods, googleEnabled: false });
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

describe('setPassword', () => {
    const fields = { new_password: 'Password123!', confirm_password: 'Password123!' };

    it('sends the new password without the current one', async () => {
        const fetch = vi.fn<FakeFetch>(async () => json(200, {}));
        await expect(run(actions.setPassword, fetch, fields)).rejects.toMatchObject({ status: 303, location: '/' });
        expect(JSON.parse(String(fetch.mock.calls[0][1]?.body))).toEqual({ new_password: 'Password123!' });
    });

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
