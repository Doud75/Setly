import { flushSync, mount, unmount } from 'svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import MembersPage from '../../src/routes/(app)/settings/members/+page.svelte';
import { invalidateAll } from '../stubs/appNavigation';

let app: Record<string, unknown> | undefined;

afterEach(async () => {
	if (app) await unmount(app);
	app = undefined;
	document.body.innerHTML = '';
	vi.unstubAllGlobals();
	invalidateAll.mockClear();
});

describe("lien d'invitation", () => {
	it.each([
		[401, 1, 'Votre session a été renouvelée. Réessayez.'],
		[500, 0, "Impossible de générer le lien d'invitation."]
	])('sur un %i, recharge la session %i fois', async (status, reloads, message) => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => Response.json({ code: 'x' }, { status }))
		);
		app = mount(MembersPage as never, {
			target: document.body,
			props: { data: { members: [], invitations: [], activeBandId: '3', user: { id: 1 } }, form: null }
		} as never);
		flushSync();

		const button = [...document.querySelectorAll('button')].find((b) =>
			b.textContent?.includes('Générer')
		);
		button!.click();
		await vi.waitFor(() => expect(document.body.textContent).toContain(message));
		expect(invalidateAll).toHaveBeenCalledTimes(reloads);
	});
});
