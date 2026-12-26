import { flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import DashboardPage from '../../src/routes/(app)/dashboard/+page.svelte';
import MembersPage from '../../src/routes/(app)/settings/members/+page.svelte';
import { submissions } from '../stubs/appForms';

let app: Record<string, unknown> | undefined;

function render(component: unknown, data: Record<string, unknown>, form: unknown = null) {
	app = mount(component as never, { target: document.body, props: { data, form } } as never);
	flushSync();
}

const text = () => document.body.textContent?.replace(/\s+/g, ' ');
const section = (id: string) => document.querySelector(`section[aria-labelledby="${id}"]`);
const forms = (action: string) => [...document.querySelectorAll<HTMLFormElement>(`form[action="${action}"]`)];

beforeEach(() => {
	submissions.length = 0;
});
afterEach(async () => {
	if (app) await unmount(app);
	app = undefined;
	document.body.innerHTML = '';
});

describe('tableau de bord', () => {
	const invitations = [
		{ id: 3, band_name: 'Les Rockers', invited_by: 'admin' },
		{ id: 4, band_name: 'Duo', invited_by: null }
	];

	it('sans aucun groupe : montre les invitations reçues, avec leurs réponses', () => {
		render(DashboardPage, { bands: [], invitations });
		expect(section('received-invitations')?.textContent).toContain('Les Rockers');
		expect(text()).toContain('admin vous invite à rejoindre ce groupe.');
		// Le compte qui a invité dans « Duo » n'existe plus.
		expect(text()?.match(/vous invite/g)).toHaveLength(1);
		for (const action of ['?/acceptInvitation', '?/declineInvitation']) {
			expect(forms(action).map((form) => new FormData(form).get('invitationId'))).toEqual(['3', '4']);
		}
	});

	it('montre aussi les invitations à une personne qui a déjà un groupe', () => {
		const bands = [{ id: 5, name: 'Mon groupe', role: 'admin', is_default: true }];
		render(DashboardPage, { bands, activeBandId: '5', invitations });
		expect(section('received-invitations')?.textContent).toContain('Les Rockers');
		expect(forms('?/switchBand')).toHaveLength(1);
	});

	it("n'affiche rien de plus sans invitation", () => {
		render(DashboardPage, { bands: [], invitations: [] });
		expect(section('received-invitations')).toBeNull();
		expect(text()).not.toContain('Invitation');
	});

	it("n'envoie qu'une réponse à la fois", async () => {
		render(DashboardPage, { bands: [], invitations });
		const submit = (action: string) =>
			forms(action)[0].dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
		submit('?/acceptInvitation');
		submit('?/declineInvitation');
		expect(submissions).toHaveLength(1);

		await submissions[0].respond();
		submit('?/declineInvitation');
		expect(submissions).toHaveLength(2);
	});

	it("explique qu'une invitation a disparu", () => {
		render(DashboardPage, { bands: [], invitations: [] }, { invitationError: "Cette invitation n'est plus disponible." });
		expect(document.querySelector('[role="alert"]')?.textContent).toContain("n'est plus disponible");
	});
});

describe('page des membres', () => {
	const data = {
		members: [{ id: 1, username: 'testuser', role: 'admin' }],
		invitations: [{ id: 3, username: 'zoe', created_at: '2026-12-26T10:00:00Z' }],
		activeBandId: '5'
	};

	it('montre les invitations en attente à part, sans les compter comme membres', () => {
		render(MembersPage, data);
		expect(text()).toContain('Membres (1)');
		expect(section('pending-invitations')?.textContent).toContain('zoe');
		expect(section('pending-invitations')?.textContent).toContain('26 décembre 2026');
		expect(new FormData(forms('?/cancelInvitation')[0]).get('invitationId')).toBe('3');
	});

	it("n'affiche pas la liste sans invitation", () => {
		render(MembersPage, { ...data, invitations: [] });
		expect(section('pending-invitations')).toBeNull();
	});

	it("invite par nom seulement, et dit que l'invitation est en attente", () => {
		render(MembersPage, data, { invitedUsername: 'zoe' });
		expect([...new FormData(forms('?/inviteMember')[0]).keys()]).toEqual(['username']);
		expect(document.querySelector('input[type="password"]')).toBeNull();
		expect(document.querySelector('[role="status"]')?.textContent?.replace(/\s+/g, ' ')).toContain(
			'Invitation en attente : zoe rejoindra le groupe'
		);
	});

	it.each(['inviteError', 'cancelError'])('montre une erreur (%s)', (field) => {
		render(MembersPage, data, { [field]: 'Raison du refus.' });
		expect(document.querySelector('[role="alert"]')?.textContent).toContain('Raison du refus.');
	});
});
