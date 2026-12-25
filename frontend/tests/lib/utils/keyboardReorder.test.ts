import { flushSync, mount, unmount } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import Harness from './fixtures/ReorderHarness.svelte';
import { SHADOW_ITEM_MARKER_PROPERTY_NAME } from 'svelte-dnd-action';
import type { SetlistItem } from '$lib/types';

const song = (id: number, title: string) => ({ id, title, item_type: 'song' as const });
const A = song(1, 'A');
const B = song(2, 'B');
const C = { id: 3, title: 'C', item_type: 'interlude' as const };

const onSave = vi.fn();
const onDndEvent = vi.fn();
let app: ReturnType<typeof mount> & { keepFocus: (update: () => Promise<void>) => Promise<void> };
type Item = Pick<SetlistItem, 'id' | 'item_type' | 'title'>;
let setData: (items: Item[]) => void;

const handleOf = (id: number) => document.querySelector<HTMLElement>(`[data-id="${id}"]`)!;
const outside = () => document.querySelector<HTMLElement>('[data-testid="outside"]')!;
const order = () =>
	[...document.querySelectorAll<HTMLElement>('[data-id]')].map((el) => Number(el.dataset.id));
const announcement = () => {
	flushSync();
	return document.querySelector('[data-testid="announcement"]')!.textContent;
};

function press(key: string, init: KeyboardEventInit = {}) {
	const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init });
	document.activeElement!.dispatchEvent(event);
	flushSync();
	return event;
}

/** Reproduit `reset_focus` de SvelteKit. */
function resetFocus() {
	document.body.tabIndex = -1;
	document.body.focus();
	document.body.removeAttribute('tabindex');
}

function click(id: number, detail: number) {
	handleOf(id).dispatchEvent(new MouseEvent('click', { bubbles: true, detail }));
	flushSync();
}

const isPressed = (id: number) => handleOf(id).getAttribute('aria-pressed') === 'true';

function grab(id: number) {
	handleOf(id).focus();
	return press(' ');
}

beforeEach(async () => {
	vi.clearAllMocks();
	const { createSubscriber } = await import('svelte/reactivity');
	let items: Item[] = [A, B, C];
	let notify = () => {};
	const subscribe = createSubscriber((update) => {
		notify = update;
	});
	setData = (newItems) => {
		items = newItems;
		notify();
		flushSync();
	};
	app = mount(Harness, {
		target: document.body,
		props: {
			get data() {
				subscribe();
				return { items };
			},
			onSave,
			onDndEvent
		}
	}) as typeof app;
	flushSync();
});

afterEach(async () => {
	await unmount(app);
	document.body.innerHTML = '';
});

describe('KeyboardReorder', () => {
	it.each([' ', 'Enter'])('saisit avec « %s » sans rien enregistrer', (key) => {
		handleOf(1).focus();
		const event = press(key);

		expect(event.defaultPrevented).toBe(true);
		expect(announcement()).toBe('Morceau A saisi, position 1 sur 3');
		expect(handleOf(1).getAttribute('aria-pressed')).toBe('true');
		expect(onSave).not.toHaveBeenCalled();
	});

	it('déplace avec les flèches en gardant le focus, sans enregistrer', () => {
		grab(1);
		press('ArrowDown');
		expect(order()).toEqual([2, 1, 3]);
		expect(announcement()).toBe('Morceau A déplacé en position 2 sur 3');
		expect(document.activeElement).toBe(handleOf(1));

		press('ArrowDown');
		press('ArrowUp');
		expect(order()).toEqual([2, 1, 3]);
		expect(document.activeElement).toBe(handleOf(1));
		expect(onSave).not.toHaveBeenCalled();
	});

	it('annonce chaque appui en bord de liste sans changer l’ordre', () => {
		grab(1);
		press('ArrowUp');
		const first = announcement();
		press('ArrowUp');
		const second = announcement();
		expect(first).toBe('Morceau A déjà en première position');
		expect(second).not.toBe(first);
		expect(second!.trim()).toBe(first);
		press(' ');

		grab(3);
		press('ArrowDown');
		expect(announcement()).toBe('Interlude C déjà en dernière position');
		expect(order()).toEqual([1, 2, 3]);
	});

	it.each([' ', 'Enter'])('dépose avec « %s » en enregistrant une fois le nouvel ordre', (key) => {
		grab(1);
		press('ArrowDown');
		press('ArrowDown');
		press(key);

		expect(onSave).toHaveBeenCalledExactlyOnceWith('[2,3,1]');
		expect(announcement()).toBe('Morceau A déposé en position 3 sur 3');
		expect(handleOf(1).getAttribute('aria-pressed')).toBe('false');
		expect(document.activeElement).toBe(handleOf(1));
	});

	it('dépose sur place sans enregistrer', () => {
		grab(2);
		press('ArrowDown');
		press('ArrowUp');
		press(' ');

		expect(announcement()).toBe('Morceau B déposé en position 2 sur 3');
		expect(onSave).not.toHaveBeenCalled();
	});

	it('annule avec Échap : ordre d’origine, focus conservé, rien d’enregistré', () => {
		grab(3);
		press('ArrowUp');
		press('ArrowUp');
		expect(order()).toEqual([3, 1, 2]);
		press('Escape');

		expect(order()).toEqual([1, 2, 3]);
		expect(announcement()).toBe('Déplacement annulé, Interlude C en position 3 sur 3');
		expect(document.activeElement).toBe(handleOf(3));
		expect(onSave).not.toHaveBeenCalled();
	});

	it('annule quand le focus part ailleurs, sans le reprendre', () => {
		grab(1);
		press('ArrowDown');
		outside().focus();
		flushSync();

		expect(order()).toEqual([1, 2, 3]);
		expect(document.activeElement).toBe(outside());
		expect(announcement()).toContain('Déplacement annulé');
		expect(onSave).not.toHaveBeenCalled();
	});

	it('annule dès qu’un pointeur est pressé, même sur une poignée', () => {
		grab(1);
		press('ArrowDown');
		handleOf(2).dispatchEvent(new Event('pointerdown', { bubbles: true }));
		flushSync();

		expect(order()).toEqual([1, 2, 3]);
		expect(handleOf(1).getAttribute('aria-pressed')).toBe('false');
		expect(onSave).not.toHaveBeenCalled();
	});

	it.each(['ArrowUp', 'ArrowDown', 'Escape', 'Tab'])(
		'laisse « %s » au navigateur sans saisie',
		(key) => {
			handleOf(2).focus();
			expect(press(key).defaultPrevented).toBe(false);
			expect(order()).toEqual([1, 2, 3]);
			expect(announcement()).toBe('');
		}
	);

	it('nomme les interludes', () => {
		grab(3);
		expect(announcement()).toBe('Interlude C saisi, position 3 sur 3');
	});

	it('ignore la répétition automatique d’Espace', () => {
		grab(1);
		press(' ', { repeat: true });
		expect(handleOf(1).getAttribute('aria-pressed')).toBe('true');
	});

	it('n’active jamais le mode clavier de svelte-dnd-action', () => {
		grab(1);
		press('ArrowDown');
		press(' ');
		expect(onDndEvent).not.toHaveBeenCalled();
	});

	it('rend le focus à la poignée après la mise à jour de la page', async () => {
		handleOf(2).focus();
		await app.keepFocus(async () => resetFocus());
		expect(document.activeElement).toBe(handleOf(2));
	});

	it('rend le focus à l’élément choisi pendant la mise à jour, pas à la poignée', async () => {
		handleOf(2).focus();
		await app.keepFocus(async () => {
			outside().focus();
			resetFocus();
		});
		expect(document.activeElement).toBe(outside());
	});

	it('conserve une nouvelle saisie quand l’enregistrement précédent se termine', async () => {
		grab(1);
		press('ArrowDown');
		press(' ');
		grab(3);
		press('ArrowUp');
		expect(order()).toEqual([2, 3, 1]);

		await app.keepFocus(async () => {
			setData([{ ...B }, { ...A }, { ...C }]);
			resetFocus();
			expect(document.activeElement).toBe(document.body);
		});

		expect(order()).toEqual([2, 3, 1]);
		expect(document.activeElement).toBe(handleOf(3));
		press('Escape');
		expect(order()).toEqual([2, 1, 3]);
		expect(onSave).toHaveBeenCalledTimes(1);
	});

	it('garde la saisie quand la fenêtre perd le focus', () => {
		grab(1);
		press('ArrowDown');
		handleOf(1).dispatchEvent(new FocusEvent('blur'));
		flushSync();

		expect(isPressed(1)).toBe(true);
		expect(order()).toEqual([2, 1, 3]);
	});

	it.each([' ', 'ArrowDown'])(
		'annule la saisie en cours sur « %s » depuis une autre poignée',
		(key) => {
			grab(1);
			press('ArrowDown');
			handleOf(3).dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
			flushSync();

			expect(order()).toEqual([1, 2, 3]);
			expect(isPressed(1)).toBe(false);
			expect(isPressed(3)).toBe(key === ' ');
			expect(document.activeElement).toBe(handleOf(3));
			expect(onSave).not.toHaveBeenCalled();
		}
	);

	it.each(['ctrlKey', 'altKey', 'metaKey', 'shiftKey'])(
		'ignore les touches avec %s',
		(modifier) => {
			handleOf(1).focus();
			for (const key of [' ', 'Enter']) {
				expect(press(key, { [modifier]: true }).defaultPrevented).toBe(false);
				expect(isPressed(1)).toBe(false);
			}
			expect(onDndEvent).not.toHaveBeenCalled();

			press(' ');
			for (const key of [' ', 'Enter', 'ArrowDown', 'Escape']) {
				expect(press(key, { [modifier]: true }).defaultPrevented).toBe(false);
			}
			expect(isPressed(1)).toBe(true);
			expect(order()).toEqual([1, 2, 3]);
		}
	);

	it('saisit et dépose sur un clic synthétique, pas sur un clic de pointeur', () => {
		click(1, 1);
		expect(isPressed(1)).toBe(false);

		click(1, 0);
		expect(isPressed(1)).toBe(true);
		expect(document.activeElement).toBe(handleOf(1));
		press('ArrowDown');
		click(1, 0);
		expect(onSave).toHaveBeenCalledExactlyOnceWith('[2,1,3]');
	});

	it('ne saisit rien pendant un glisser à la souris', () => {
		setData([A, { ...B, [SHADOW_ITEM_MARKER_PROPERTY_NAME]: true } as Item, C]);
		grab(1);
		expect(isPressed(1)).toBe(false);
		expect(announcement()).toBe('');
	});

	it('adopte l’ordre du serveur si l’élément saisi n’a pas bougé', () => {
		grab(1);
		setData([C, song(4, 'D'), A, B]);
		expect(order()).toEqual([3, 4, 1, 2]);
		expect(isPressed(1)).toBe(true);

		press(' ');
		expect(onSave).not.toHaveBeenCalled();
	});

	it('ne replace que l’élément déplacé dans l’ordre reçu du serveur', () => {
		grab(1);
		press('ArrowDown');
		setData([song(4, 'D'), C, B, A]);
		expect(order()).toEqual([4, 1, 3, 2]);

		press('Escape');
		expect(order()).toEqual([4, 3, 2, 1]);
	});

	it('abandonne la saisie si l’élément saisi disparaît', () => {
		grab(1);
		setData([B, C]);
		expect(order()).toEqual([2, 3]);
		expect(announcement()).toBe('Déplacement annulé');
	});
});
