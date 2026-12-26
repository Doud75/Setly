// @vitest-environment node
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { actions as accountActions, load } from '../../src/routes/(app)/settings/account/+page.server';
import { actions as dashboardActions } from '../../src/routes/(app)/dashboard/+page.server';
import { actions as membersActions } from '../../src/routes/(app)/settings/members/+page.server';
import { actions as joinActions } from '../../src/routes/(public)/join/[token]/+page.server';

type Fields = Record<string, string>;

const outdated = () =>
	Response.json({ error: 'Reconnectez-vous.', code: 'SESSION_OUTDATED' }, { status: 401 });

function fakeEvent(path: string, fields: Fields, respond: () => Response) {
	const url = new URL(path, 'http://localhost');
	return {
		url,
		params: { token: 'abc' },
		locals: { user: { id: 1 }, token: 'jwt', activeBandId: '3' },
		cookies: { get: () => undefined, set: vi.fn(), delete: vi.fn() },
		request: new Request(url, { method: 'POST', body: new URLSearchParams(fields) }),
		fetch: vi.fn(async () => respond())
	};
}

const run = (handler: unknown, event: unknown) =>
	Promise.resolve((handler as (event: unknown) => unknown)(event));

const passwords = { new_password: 'Password123!', confirm_password: 'Password123!' };

// Toutes les actions qui appellent une route refusant un ancien JWT.
const cases: [string, unknown, string, Fields][] = [
	[
		'changePassword',
		accountActions.changePassword,
		'/settings/account',
		{ ...passwords, current_password: 'x' }
	],
	['setPassword', accountActions.setPassword, '/settings/account', passwords],
	['unlinkGoogle', accountActions.unlinkGoogle, '/settings/account', { current_password: 'x' }],
	[
		'createToken',
		accountActions.createToken,
		'/settings/account',
		{ token_name: 'x', scopes: 'songs:read', expiration: '90' }
	],
	['revokeToken', accountActions.revokeToken, '/settings/account', { token_id: '3' }],
	['saveEmail', accountActions.saveEmail, '/settings/account', { email: 'zoe@exemple.test' }],
	['resendEmail', accountActions.resendEmail, '/settings/account', {}],
	['removeEmail', accountActions.removeEmail, '/settings/account', {}],
	['createBand', dashboardActions.createBand, '/dashboard', { name: 'x' }],
	['setDefault', dashboardActions.setDefault, '/dashboard', { bandId: '3' }],
	['leaveBand', dashboardActions.leaveBand, '/dashboard', { bandId: '3' }],
	['removeMember', membersActions.removeMember, '/settings/members', { userId: '3' }],
	['updateRole', membersActions.updateRole, '/settings/members', { userId: '3', role: 'admin' }],
	['join', joinActions.default, '/join/abc', {}]
];

beforeEach(() => void vi.spyOn(console, 'error').mockImplementation(() => {}));
afterEach(() => void vi.restoreAllMocks());

describe('JWT antérieur au dernier changement de mot de passe', () => {
	it.each(cases)('%s recharge la page', async (name, action, path, fields) => {
		const event = fakeEvent(`${path}?/${name}`, fields, outdated);
		await expect(run(action, event)).rejects.toMatchObject({ status: 303, location: path });
		expect(event.fetch).toHaveBeenCalledOnce();
	});

	it.each(cases)('%s garde ses propres erreurs pour un autre 401', async (name, action, path, fields) => {
		const event = fakeEvent(`${path}?/${name}`, fields, () =>
			Response.json({ error: 'x', code: 'UNAUTHORIZED' }, { status: 401 })
		);
		expect(await run(action, event)).toMatchObject({ status: 401 });
	});

	it('la page du compte se recharge au lieu de perdre ses sections', async () => {
		const event = fakeEvent('/settings/account', {}, outdated);
		await expect(run(load, event)).rejects.toMatchObject({
			status: 303,
			location: '/settings/account'
		});
	});

	it('la page du compte mène à la connexion quand la session est perdue', async () => {
		const event = fakeEvent('/settings/account', {}, outdated);
		await expect(run(load, { ...event, locals: { user: null } })).rejects.toMatchObject({
			status: 303,
			location: '/login'
		});
		expect(event.fetch).not.toHaveBeenCalled();
	});
});
