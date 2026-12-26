import { flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, expect, it } from 'vitest';
import DashboardPage from '../../src/routes/(app)/dashboard/+page.svelte';
import { submissions } from '../stubs/appForms';

const band = (id: number, name: string, is_default = false) => ({ id, name, role: 'member', is_default });

let app: Record<string, unknown>;
// Réactif : `props.data` change comme après un rechargement des données par SvelteKit.
const props = $state<{ data: Record<string, unknown>; form: null }>({ data: {}, form: null });

function load(bands: unknown[]) {
	props.data = { bands, invitations: [], activeBandId: '1' };
	flushSync();
}

const names = () => [...document.querySelectorAll('form[action="?/switchBand"] h2')].map((h) => h.textContent);
const defaultButtons = () => [...document.querySelectorAll<HTMLButtonElement>('form[action="?/setDefault"] button')];
const defaults = () => defaultButtons().map((button) => button.disabled);

async function chooseDefault(index: number, type: string) {
	defaultButtons()[index]
		.closest('form')!
		.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
	await submissions.at(-1)!.respond({ type });
	flushSync();
}

beforeEach(() => {
	submissions.length = 0;
	props.data = { bands: [band(1, 'Duo', true), band(2, 'Trio')], invitations: [], activeBandId: '1' };
	app = mount(DashboardPage as never, { target: document.body, props } as never);
	flushSync();
});
afterEach(async () => {
	await unmount(app);
	document.body.innerHTML = '';
});

it('suit les groupes rechargés', () => {
	load([band(1, 'Duo', true), band(2, 'Trio'), band(3, 'Quatuor')]);
	expect(names()).toEqual(['Duo', 'Trio', 'Quatuor']);
	load([band(3, 'Quatuor', true)]);
	expect(names()).toEqual(['Quatuor']);
});

it('montre tout de suite le nouveau groupe par défaut, sauf en cas d\'échec', async () => {
	await chooseDefault(1, 'failure');
	expect(defaults()).toEqual([true, false]);
	await chooseDefault(1, 'success');
	expect(defaults()).toEqual([false, true]);
});

it('garde ce choix tant que les groupes ne sont pas rechargés, puis suit le serveur', async () => {
	await chooseDefault(1, 'success');
	props.data = { ...props.data };
	flushSync();
	expect(defaults()).toEqual([false, true]);

	load([band(1, 'Duo', true), band(2, 'Trio')]);
	expect(defaults()).toEqual([true, false]);
});
