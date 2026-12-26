import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import * as dashboard from '../../src/routes/(app)/dashboard/+page.server';
import * as members from '../../src/routes/(app)/settings/members/+page.server';
import { load as loadMembersPage } from '../../src/routes/(app)/settings/members/+page';

type Handler = (event: unknown) => Promise<unknown>;
type FakeFetch = (url: string, init?: RequestInit) => Promise<Response>;

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
const empty = (status: number) => async () => new Response(null, { status });

let jar: Map<string, string>;
let cookieOptions: Record<string, unknown>;
let logged: ReturnType<typeof vi.spyOn>;

function run(handler: unknown, fetch: FakeFetch, fields: Record<string, string> = {}, role = 'admin') {
	const formData = new FormData();
	for (const [name, value] of Object.entries(fields)) formData.set(name, value);
	return (handler as Handler)({
		fetch,
		request: { formData: async () => formData },
		locals: { user: { id: 1, username: 'testuser', role }, activeBandId: '5' },
		cookies: {
			get: (name: string) => jar.get(name),
			set: (name: string, value: string, options: unknown) => {
				jar.set(name, value);
				cookieOptions[name] = options;
			}
		}
	});
}

beforeEach(() => {
	jar = new Map();
	cookieOptions = {};
	logged = vi.spyOn(console, 'error').mockImplementation(() => {});
});
afterEach(() => {
	vi.restoreAllMocks();
});

const invitationFailures: [string, () => Promise<Response>][] = [
	['une erreur du backend', async () => json(500, { error: 'x' })],
	['une requête rejetée', () => Promise.reject(new Error('down'))]
];

describe('chargement du tableau de bord', () => {
	const bands = [{ id: 5, name: 'Duo' }];
	const load = (invitations: () => Promise<Response>, bandsStatus = 200) =>
		run(dashboard.load, async (url) =>
			url === '/api/user/invitations' ? invitations() : json(bandsStatus, bands)
		);

	it("donne les invitations, même si les groupes n'ont pas pu être chargés", async () => {
		const invitations = [{ id: 3, band_name: 'Les Rockers', invited_by: 'admin' }];
		expect(await load(async () => json(200, invitations))).toEqual({ bands, invitations, activeBandId: '5' });
		expect(await load(async () => json(200, invitations), 500)).toEqual({ bands: [], invitations });
	});

	it.each(invitationFailures)('garde les groupes et journalise %s', async (_, fails) => {
		expect(await load(fails)).toEqual({ bands, invitations: [], activeBandId: '5' });
		expect(logged).toHaveBeenCalledOnce();
	});
});

describe('réponse à une invitation', () => {
	const fields = { invitationId: '3' };
	const joined = async () => json(200, { success: true, band_id: 9, band_name: 'Les Rockers' });
	const accept = (fetch: FakeFetch) => run(dashboard.actions.acceptInvitation, fetch, fields);

	it('accepte, puis active le premier groupe', async () => {
		const fetch = vi.fn<FakeFetch>(joined);
		await expect(accept(fetch)).rejects.toMatchObject({ status: 303, location: '/' });
		expect(fetch).toHaveBeenCalledWith('/api/user/invitations/3/accept', { method: 'POST' });
		expect(jar.get('active_band_id')).toBe('9');
		expect(JSON.parse(jar.get('user_bands')!)).toEqual([{ id: 9, name: 'Les Rockers' }]);
	});

	it('protège les cookies et les garde aussi longtemps que la session', async () => {
		await expect(accept(joined)).rejects.toMatchObject({ status: 303 });
		const options = { path: '/', httpOnly: true, sameSite: 'lax', maxAge: 60 * 60 * 24 * 180 };
		expect(cookieOptions).toEqual({
			active_band_id: expect.objectContaining(options),
			user_bands: expect.objectContaining(options)
		});
	});

	it.each([
		['ajoute le groupe aux autres', [{ id: 5, name: 'Duo' }], [5, 9]],
		['ne met pas le groupe en double', [{ id: 9, name: 'Les Rockers' }], [9]]
	])('%s', async (_, before, ids) => {
		jar.set('user_bands', JSON.stringify(before));
		await expect(accept(joined)).rejects.toMatchObject({ status: 303 });
		expect(JSON.parse(jar.get('user_bands')!).map((b: { id: number }) => b.id)).toEqual(ids);
		expect(jar.get('active_band_id')).toBe('9');
	});

	it("n'est pas un échec quand l'admin a annulé : la page se recharge", async () => {
		expect(await accept(empty(404))).toEqual({
			invitationError: "Cette invitation n'est plus disponible."
		});
		expect(jar.size).toBe(0);
	});

	it('ne change pas les cookies en cas de panne', async () => {
		expect(await accept(empty(500))).toMatchObject({
			status: 500,
			data: { invitationError: "Impossible d'accepter l'invitation. Réessayez." }
		});
		expect(jar.size).toBe(0);
	});

	it.each([204, 404])('refuse (%i)', async (status) => {
		const fetch = vi.fn<FakeFetch>(empty(status));
		expect(await run(dashboard.actions.declineInvitation, fetch, fields)).toEqual({
			invitationDeclined: true
		});
		expect(fetch).toHaveBeenCalledWith('/api/user/invitations/3', { method: 'DELETE' });
	});

	it('signale un refus en échec', async () => {
		expect(await run(dashboard.actions.declineInvitation, empty(500), fields)).toMatchObject({
			status: 500,
			data: { invitationError: "Impossible de refuser l'invitation. Réessayez." }
		});
	});
});

describe('page des membres', () => {
	const invitations = [{ id: 3, username: 'zoe', created_at: '2026-12-26T10:00:00Z' }];

	it('charge les invitations du groupe actif', async () => {
		const fetch = vi.fn<FakeFetch>(async () => json(200, invitations));
		expect(await run(members.load, fetch)).toEqual({ invitations });
		expect(fetch).toHaveBeenCalledWith('/api/bands/5/member-invitations', undefined);
	});

	it('ne demande rien pour un simple membre', async () => {
		const fetch = vi.fn<FakeFetch>();
		expect(await run(members.load, fetch, {}, 'member')).toEqual({ invitations: [] });
		expect(fetch).not.toHaveBeenCalled();
	});

	it.each(invitationFailures)('reste utilisable et journalise %s', async (_, fails) => {
		expect(await run(members.load, fails)).toEqual({ invitations: [] });
		expect(logged).toHaveBeenCalledOnce();
	});

	it('transmet les membres et les invitations à la page', async () => {
		const bandMembers = [{ id: 1, username: 'testuser', role: 'admin' }];
		const event = {
			fetch: async () => json(200, bandMembers),
			parent: async () => ({ user: { role: 'admin' }, activeBandId: '5' }),
			data: { invitations }
		};
		expect(await (loadMembersPage as unknown as Handler)(event)).toEqual({ members: bandMembers, invitations });
	});

	it('invite par nom, sans jamais envoyer de mot de passe', async () => {
		const fetch = vi.fn<FakeFetch>(async () => json(201, { status: 'invited', username: 'zoe' }));
		expect(
			await run(members.actions.inviteMember, fetch, { username: ' zoe ', password: 'StrongPass1!' })
		).toEqual({ invitedUsername: 'zoe' });
		expect(fetch.mock.calls[0][0]).toBe('/api/bands/5/members');
		expect(JSON.parse(String(fetch.mock.calls[0][1]?.body))).toEqual({ username: 'zoe' });
	});

	it("oriente vers le lien d'invitation quand le nom est inconnu", async () => {
		const unknown = async () => json(400, { error: 'un mot de passe est requis', code: 'PASSWORD_REQUIRED' });
		const result = await run(members.actions.inviteMember, unknown, { username: 'inconnu' });
		expect(result).toMatchObject({ status: 404 });
		const { inviteError } = (result as { data: { inviteError: string } }).data;
		expect(inviteError).toContain('Aucun compte ne porte ce nom.');
		expect(inviteError).toContain('« Inviter par lien »');
		expect(inviteError).not.toContain('mot de passe');
	});

	it("montre l'erreur du backend", async () => {
		const error = 'Cet utilisateur est déjà membre du groupe.';
		expect(
			await run(members.actions.inviteMember, async () => json(409, { error }), { username: 'zoe' })
		).toMatchObject({ status: 409, data: { inviteError: error } });
	});

	it.each([
		[204, { invitationCancelled: true }],
		[404, { cancelError: "Cette invitation n'est plus en attente." }],
		[500, { status: 500, data: { cancelError: "Impossible d'annuler l'invitation. Réessayez." } }]
	])('annule une invitation (%i)', async (status, expected) => {
		const fetch = vi.fn<FakeFetch>(empty(status));
		expect(await run(members.actions.cancelInvitation, fetch, { invitationId: '3' })).toMatchObject(expected);
		expect(fetch).toHaveBeenCalledWith('/api/bands/5/member-invitations/3', { method: 'DELETE' });
	});
});
