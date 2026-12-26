import { createRawSnippet, flushSync, mount, tick, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { modalStore } from '$lib/stores/modalStore';
import RevokeTokenForm from '$lib/components/account/RevokeTokenForm.svelte';
import Layout from '../../src/routes/+layout.svelte';
import DashboardPage from '../../src/routes/(app)/dashboard/+page.svelte';
import { submissions } from '../stubs/appForms';
import { startNavigation } from '../stubs/appNavigation';
import FocusingContent from './fixtures/FocusingContent.svelte';
import MenuPage from './fixtures/MenuPage.svelte';
import ModalHarness from './fixtures/ModalHarness.svelte';

vi.mock('$lib/components/PWABadge.svelte', () => ({ default: () => {} }));
vi.mock('$lib/components/OfflineIndicator.svelte', () => ({ default: () => {} }));

const FORM = `
	<h2>Renommer</h2>
	<input id="first">
	<button id="middle">Annuler</button>
	<button id="last">Valider</button>`;

let app: Record<string, unknown> | undefined;

const get = (selector: string) => document.querySelector<HTMLElement>(selector)!;
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
const focused = () => document.activeElement;

function render(component: unknown, props: Record<string, unknown> = {}) {
	// `#persistent` joue l'en-tête du site, qui reste en place quand la page change.
	document.body.innerHTML = '<div><a id="persistent" href="/">Setly</a><div id="page"></div></div>';
	app = mount(component as never, { target: get('#page'), props } as never);
	flushSync();
}

async function leave() {
	if (app) await unmount(app);
	app = undefined;
}

const html = (content: string) =>
	createRawSnippet(() => ({ render: () => `<div id="content">${content}</div>` }));

async function click(element: HTMLElement) {
	element.focus();
	element.click();
	await tick();
}

async function open(content = FORM, props: Record<string, unknown> = {}) {
	render(ModalHarness, { children: html(content), ...props });
	await click(get('#trigger'));
}

async function press(key: string, init: KeyboardEventInit = {}) {
	const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init });
	(document.activeElement ?? document.body).dispatchEvent(event);
	await tick();
	return event;
}

const tab = () => press('Tab');
const shiftTab = () => press('Tab', { shiftKey: true });

beforeEach(() => {
	submissions.length = 0;
});
afterEach(async () => {
	modalStore.close();
	await leave();
	document.body.innerHTML = '';
});

describe('sémantique', () => {
	it('est un dialogue modal nommé par son titre', async () => {
		await open();
		expect(dialog()!.getAttribute('aria-modal')).toBe('true');
		const title = document.getElementById(dialog()!.getAttribute('aria-labelledby')!);
		expect(title).toBe(get('h2'));
	});

	it('suit un titre remplacé, et ne référence rien sans titre', async () => {
		await open();
		get('#content').innerHTML = '<h3>Étape 2</h3>';
		await vi.waitFor(() => expect(get('h3').id).toBeTruthy());
		expect(dialog()!.getAttribute('aria-labelledby')).toBe(get('h3').id);

		get('h3').remove();
		await vi.waitFor(() => expect(dialog()!.hasAttribute('aria-labelledby')).toBe(false));
	});
});

describe('focus à l’ouverture', () => {
	it('va au premier élément utilisable', async () => {
		await open(`<input type="hidden"><button disabled>Non</button>${FORM}`);
		expect(focused()).toBe(get('#first'));
	});

	it('va à la modale quand rien n’est focalisable', async () => {
		await open('<h2>Patientez</h2>');
		expect(focused()).toBe(dialog());
	});

	it('respecte `autofocus`', async () => {
		await open(`${FORM}<button id="wanted" autofocus>Ici</button>`);
		expect(focused()).toBe(get('#wanted'));
	});

	it('respecte un focus placé par le contenu', async () => {
		render(Layout);
		modalStore.open(FocusingContent, {});
		await tick();
		expect(focused()).toBe(get('#chosen'));
	});
});

describe('Tab', () => {
	it('boucle aux deux extrémités', async () => {
		await open();
		get('#last').focus();
		expect((await tab()).defaultPrevented).toBe(true);
		expect(focused()).toBe(get('#first'));

		expect((await shiftTab()).defaultPrevented).toBe(true);
		expect(focused()).toBe(get('#last'));
	});

	it('laisse faire le navigateur entre les deux', async () => {
		await open();
		get('#middle').focus();
		expect((await tab()).defaultPrevented).toBe(false);
		expect((await shiftTab()).defaultPrevented).toBe(false);
	});

	it('part de la modale elle-même vers le premier ou le dernier', async () => {
		await open();
		dialog()!.focus();
		await shiftTab();
		expect(focused()).toBe(get('#last'));
		dialog()!.focus();
		await tab();
		expect(focused()).toBe(get('#first'));
	});

	it.each([
		['désactivé', '<button disabled>X</button>'],
		['désactivé par son groupe', '<fieldset disabled><input></fieldset>'],
		['caché', '<input type="hidden">'],
		['hors tabulation', '<button tabindex="-1">X</button>'],
		['masqué par un parent', '<div style="display: none"><button>X</button></div>'],
		['invisible', '<div style="visibility: hidden"><button>X</button></div>'],
		['inerte', '<div inert><button>X</button></div>'],
		['replié', '<details><button>X</button></details>']
	])('ignore un élément %s', async (_, ignored) => {
		await open(`${ignored}${FORM}${ignored}`);
		expect(focused()).toBe(get('#first'));
		await shiftTab();
		expect(focused()).toBe(get('#last'));
		await tab();
		expect(focused()).toBe(get('#first'));
	});

	it('traite un groupe de boutons radio comme un seul arrêt', async () => {
		await open(`${FORM}<input type="radio" name="r" id="on" checked><input type="radio" name="r">`);
		await shiftTab();
		expect(focused()).toBe(get('#on'));
		await tab();
		expect(focused()).toBe(get('#first'));
	});

	it('suit le contenu quand il change', async () => {
		await open();
		get('#content').insertAdjacentHTML('beforeend', '<button id="added">Plus</button>');
		await shiftTab();
		expect(focused()).toBe(get('#added'));

		get('#content').innerHTML = '<p>Terminé</p>';
		expect(focused()).toBe(document.body);
		expect((await tab()).defaultPrevented).toBe(true);
		expect(focused()).toBe(dialog());
		expect((await tab()).defaultPrevented).toBe(true);
		expect(focused()).toBe(dialog());
	});

	it('ramène un focus sorti de la modale', async () => {
		await open();
		get('#persistent').focus();
		await tab();
		expect(focused()).toBe(get('#first'));

		get('#persistent').focus();
		await shiftTab();
		expect(focused()).toBe(get('#last'));
	});
});

describe('fermeture', () => {
	it('par Échap, rend le focus au déclencheur', async () => {
		await open();
		await press('Escape');
		expect(dialog()).toBeNull();
		expect(focused()).toBe(get('#trigger'));
	});

	it('par Échap même si le focus est sorti, et à chaque réouverture', async () => {
		await open();
		await press('Escape');
		await click(get('#trigger'));
		get('#persistent').focus();
		await press('Escape');
		expect(dialog()).toBeNull();
		expect(focused()).toBe(get('#trigger'));
	});

	it.each([
		['isComposing', { isComposing: true }],
		['code 229 (Safari)', { keyCode: 229 }]
	])('ignore Échap pendant une saisie IME : %s', async (_, init) => {
		await open();
		await press('Escape', init);
		expect(dialog()).not.toBeNull();
	});

	it('laisse Échap au contenu qui s’en sert déjà', async () => {
		await open();
		get('#first').addEventListener('keydown', (event) => event.preventDefault());
		await press('Escape');
		expect(dialog()).not.toBeNull();
	});

	it('reste bloquée au clavier quand l’appelant la refuse', async () => {
		let canClose = false;
		await open(FORM, { canClose: () => canClose });
		await press('Escape');
		expect(dialog()).not.toBeNull();
		expect(focused()).toBe(get('#first'));

		canClose = true;
		await press('Escape');
		expect(dialog()).toBeNull();
	});

	it('par un clic sur l’arrière-plan, mais pas dans la modale', async () => {
		await open();
		get('h2').click();
		dialog()!.click();
		await tick();
		expect(dialog()).not.toBeNull();

		dialog()!.parentElement!.click();
		await tick();
		expect(dialog()).toBeNull();
		expect(focused()).toBe(get('#trigger'));
	});

	it('déclencheur supprimé : le focus va au plus proche voisin restant', async () => {
		await open();
		get('#page').insertAdjacentHTML('beforeend', '<button id="neighbour">Suivant</button>');
		get('#trigger').remove();
		await press('Escape');
		expect(dialog()).toBeNull();
		expect(focused()).toBe(get('#neighbour'));
	});

	it('déclencheur désactivé : le focus va au plus proche voisin', async () => {
		await open();
		(get('#trigger') as HTMLButtonElement).disabled = true;
		await press('Escape');
		expect(focused()).toBe(get('#persistent'));
	});

	it('plus rien à focaliser : aucune erreur', async () => {
		await open();
		get('#trigger').remove();
		get('#persistent').remove();
		await press('Escape');
		expect(dialog()).toBeNull();
		expect(focused()).toBe(document.body);
	});
});

describe('changement de page', () => {
	it('ne laisse ni écouteur ni focus quand la page emporte la modale', async () => {
		const canClose = vi.fn(() => true);
		await open(FORM, { canClose });
		await leave();

		expect(dialog()).toBeNull();
		expect(focused()).toBe(document.body);
		expect((await tab()).defaultPrevented).toBe(false);
		expect((await press('Escape')).defaultPrevented).toBe(false);
		expect(canClose).not.toHaveBeenCalled();
	});

	it('ferme une modale ouverte par `modalStore`', async () => {
		render(Layout);
		modalStore.open(RevokeTokenForm, { tokenId: 1, tokenName: 'Script' });
		await tick();
		expect(dialog()).not.toBeNull();

		startNavigation();
		await tick();
		expect(dialog()).toBeNull();
		expect((await tab()).defaultPrevented).toBe(false);
	});
});

describe('appelants', () => {
	const page = createRawSnippet(() => ({
		render: () => '<div id="slot"></div>',
		setup: (slot) => {
			const menu = mount(MenuPage, { target: slot as HTMLElement });
			return () => void unmount(menu);
		}
	}));

	it('ouverte depuis un menu qui se referme : le focus revient au bouton du menu', async () => {
		render(Layout, { children: page });
		const menuButton = get('[aria-haspopup]');
		await click(menuButton);
		await click(get('[role="menuitem"]'));

		expect(document.querySelector('[role="menu"]')).toBeNull();
		expect(focused()!.textContent).toBe('Annuler');
		expect(dialog()!.getAttribute('aria-labelledby')).toBe(get('h3').id);
		await press('Escape');
		expect(focused()).toBe(menuButton);
	});

	it('déclencheur supprimé par l’action, après la réponse du serveur', async () => {
		render(Layout, {
			children: html('<ul><li><button id="revoke">Révoquer</button></li></ul><input id="next">')
		});
		get('#revoke').focus();
		modalStore.open(RevokeTokenForm, { tokenId: 1, tokenName: 'Script' });
		await tick();

		dialog()!
			.querySelector('form')!
			.dispatchEvent(new Event('submit', { cancelable: true }));
		get('ul').remove();
		await submissions[0].respond();
		await tick();
		expect(dialog()).toBeNull();
		expect(focused()).toBe(get('#next'));
	});

	it('ouvertures successives : le focus revient chaque fois au dernier déclencheur', async () => {
		render(Layout, { children: html('<button id="a">A</button><button id="b">B</button>') });
		for (const trigger of ['#a', '#b']) {
			get(trigger).focus();
			modalStore.open(RevokeTokenForm, { tokenId: 1, tokenName: trigger });
			await tick();
			await press('Escape');
			expect(focused()).toBe(get(trigger));
		}
	});

	it('tableau de bord : les deux modales sont nommées et rendent le focus', async () => {
		const band = { id: 1, name: 'Les Rockers', role: 'admin', is_default: true };
		render(DashboardPage, { data: { bands: [band], invitations: [], activeBandId: '1' }, form: null });

		for (const [name, title] of [
			['Créer un groupe', 'Créer un nouveau groupe'],
			['Quitter Les Rockers', 'Quitter le groupe']
		]) {
			const trigger = [...document.querySelectorAll('button')].find(
				(button) => (button.ariaLabel ?? button.textContent.trim()) === name
			)!;
			await click(trigger);
			expect(document.getElementById(dialog()!.getAttribute('aria-labelledby')!)!.textContent).toBe(
				title
			);
			expect(dialog()!.contains(focused())).toBe(true);
			await press('Escape');
			expect(focused()).toBe(trigger);
		}
	});
});
