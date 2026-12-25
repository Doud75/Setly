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
        expect(await run(load, async () => json(200, [{ id: 1 }]))).toEqual({ apiTokens: [{ id: 1 }] });
    });

    it('returns null when the list responds with an error', async () => {
        expect(await run(load, async () => json(500, { error: 'x' }))).toEqual({ apiTokens: null });
    });

    it('returns null when the request is rejected', async () => {
        expect(await run(load, () => Promise.reject(new Error('down')))).toEqual({ apiTokens: null });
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
