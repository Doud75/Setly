import { flushSync } from 'svelte';
import { SHADOW_ITEM_MARKER_PROPERTY_NAME } from 'svelte-dnd-action';
import type { SetlistItem } from '$lib/types';

type ReorderableItem = Pick<SetlistItem, 'id' | 'item_type' | 'title'>;

type KeyboardReorderOptions<T extends ReorderableItem> = {
	getItems: () => T[];
	setItems: (items: T[]) => void;
	save: () => void;
};

type Grab = {
	id: number;
	handle: HTMLElement;
	/** Ordre à rétablir en cas d'annulation. */
	originIds: number[];
	/** Ordre en cours de construction. */
	currentIds: number[];
};

export const REORDER_INSTRUCTIONS_ID = 'reorder-instructions';
export const REORDER_INSTRUCTIONS =
	'Appuyez sur Espace ou Entrée pour saisir l’élément, sur les flèches haut et bas pour le déplacer, ' +
	'sur Espace ou Entrée pour le déposer, ou sur Échap pour annuler.';

const idsOf = (items: ReorderableItem[]) => items.map((item) => item.id);

const isSameOrder = (a: number[], b: number[]) =>
	a.length === b.length && a.every((id, index) => id === b[index]);

function sortByIds<T extends ReorderableItem>(items: T[], ids: number[]): T[] {
	const rank = new Map(ids.map((id, index) => [id, index]));
	const rankOf = (item: T) => rank.get(item.id) ?? ids.length;
	return [...items].sort((a, b) => rankOf(a) - rankOf(b));
}

function describe(item: ReorderableItem): string {
	const kind = item.item_type === 'interlude' ? 'Interlude' : 'Morceau';
	return `${kind} ${item.title || 'sans titre'}`;
}

/**
 * Mode déplacement au clavier d'une liste triée par `svelte-dnd-action`, en remplacement de celui
 * de la librairie. À instancier pendant l'initialisation d'un composant.
 */
export class KeyboardReorder<T extends ReorderableItem> {
	grabbedId = $state<number | null>(null);
	announcement = $state('');

	#options: KeyboardReorderOptions<T>;
	#grab: Grab | null = null;
	#isMovingNode = false;
	#pendingUpdates = 0;

	constructor(options: KeyboardReorderOptions<T>) {
		this.#options = options;
		$effect.pre(() => this.#reconcile());
	}

	/** Action à poser sur la poignée de chaque élément. */
	handle = (node: HTMLElement, item: T) => {
		let current = item;

		const onKeydown = (event: KeyboardEvent) => this.#onKeydown(event, node, current);
		// Une technologie d'assistance active la poignée par un clic synthétique, sans pointeur.
		const onClick = (event: MouseEvent) => {
			if (event.detail === 0) this.#toggle(node, current);
		};
		const onBlur = (event: FocusEvent) => {
			if (this.#grab?.handle !== node || this.#isMovingNode) return;
			// La fenêtre a perdu le focus, pas la poignée.
			if (document.activeElement === node) return;
			// SvelteKit envoie le focus sur `body` après une action de formulaire : ce n'est pas un départ.
			const hasNoTarget = !event.relatedTarget || event.relatedTarget === document.body;
			if (this.#pendingUpdates > 0 && hasNoTarget) return;
			this.#cancel();
		};

		// En capture, pour passer avant le mode clavier de svelte-dnd-action.
		node.addEventListener('keydown', onKeydown, { capture: true });
		node.addEventListener('click', onClick);
		node.addEventListener('blur', onBlur);

		return {
			update: (newItem: T) => {
				current = newItem;
			},
			destroy: () => {
				node.removeEventListener('keydown', onKeydown, { capture: true });
				node.removeEventListener('click', onClick);
				node.removeEventListener('blur', onBlur);
				if (this.#grab?.handle === node) this.#release();
			}
		};
	};

	/**
	 * Exécute la mise à jour qui suit un enregistrement, puis rend le focus que SvelteKit a déplacé
	 * sur `body` au dernier élément qui l'avait.
	 */
	async keepFocus(update: () => Promise<void>): Promise<void> {
		let lastFocused = document.activeElement;
		const trackFocus = (event: FocusEvent) => {
			if (event.target !== document.body) lastFocused = event.target as Element;
		};

		document.addEventListener('focusin', trackFocus);
		this.#pendingUpdates++;
		try {
			await update();
		} finally {
			this.#pendingUpdates--;
			document.removeEventListener('focusin', trackFocus);
		}

		const hasLostFocus = !document.activeElement || document.activeElement === document.body;
		if (hasLostFocus && lastFocused instanceof HTMLElement && lastFocused.isConnected) {
			lastFocused.focus({ preventScroll: true });
		}
		if (this.#grab && document.activeElement !== this.#grab.handle) this.#cancel();
	}

	#onKeydown(event: KeyboardEvent, node: HTMLElement, item: T) {
		if (this.#grab && this.#grab.handle !== node) this.#cancel(node);

		const isToggleKey = event.key === ' ' || event.key === 'Enter';
		// Même avec un modificateur, ces touches activeraient le mode clavier de la librairie.
		if (isToggleKey) event.stopImmediatePropagation();
		if (event.ctrlKey || event.altKey || event.metaKey || event.shiftKey) return;

		if (isToggleKey) {
			event.preventDefault();
			if (!event.repeat) this.#toggle(node, item);
			return;
		}

		if (!this.#grab) return;

		switch (event.key) {
			case 'ArrowUp':
				this.#move(-1);
				break;
			case 'ArrowDown':
				this.#move(1);
				break;
			case 'Escape':
				this.#cancel(node);
				break;
			default:
				return;
		}
		event.preventDefault();
		event.stopImmediatePropagation();
	}

	#toggle(node: HTMLElement, item: T) {
		if (this.#grab?.handle === node) {
			this.#drop();
			return;
		}
		this.#cancel(node);
		this.#start(node, item);
	}

	#start(node: HTMLElement, item: T) {
		const items = this.#options.getItems();
		// Un glisser à la souris est en cours : la liste contient un élément fantôme.
		if (items.some((other) => SHADOW_ITEM_MARKER_PROPERTY_NAME in other)) return;

		node.focus();
		const ids = idsOf(items);
		this.#grab = { id: item.id, handle: node, originIds: ids, currentIds: ids };
		this.grabbedId = item.id;
		window.addEventListener('pointerdown', this.#onPointerDown, { capture: true });
		this.#announce(`${describe(item)} saisi, ${this.#position(item.id)}`);
	}

	#move(offset: -1 | 1) {
		const grab = this.#grab!;
		const items = [...this.#options.getItems()];
		const from = items.findIndex((item) => item.id === grab.id);
		const to = from + offset;
		const item = items[from];

		if (to < 0 || to >= items.length) {
			this.#announce(`${describe(item)} déjà en ${to < 0 ? 'première' : 'dernière'} position`);
			return;
		}

		items.splice(from, 1);
		items.splice(to, 0, item);
		grab.currentIds = idsOf(items);
		this.#render(items, grab.handle);
		this.#announce(`${describe(item)} déplacé en ${this.#position(grab.id)}`);
	}

	#drop() {
		const grab = this.#grab!;
		const item = this.#options.getItems().find((other) => other.id === grab.id)!;
		const hasChanged = !isSameOrder(grab.originIds, grab.currentIds);

		this.#release();
		this.#announce(`${describe(item)} déposé en ${this.#position(grab.id)}`);
		if (hasChanged) this.#options.save();
	}

	#cancel(focusTarget: HTMLElement | null = null) {
		const grab = this.#grab;
		if (!grab) return;

		this.#release();
		const items = sortByIds(this.#options.getItems(), grab.originIds);
		if (!isSameOrder(grab.originIds, grab.currentIds)) {
			this.#render(items, focusTarget);
		}
		const item = items.find((other) => other.id === grab.id)!;
		this.#announce(`Déplacement annulé, ${describe(item)} en ${this.#position(grab.id)}`);
	}

	#release() {
		window.removeEventListener('pointerdown', this.#onPointerDown, { capture: true });
		this.#grab = null;
		this.grabbedId = null;
	}

	#onPointerDown = () => this.#cancel();

	/**
	 * Des données rechargées pendant une saisie (fin d'un enregistrement précédent) remplacent la
	 * liste : elles deviennent l'ordre d'origine, où seul l'élément déjà déplacé garde sa place.
	 */
	#reconcile() {
		if (this.grabbedId === null || !this.#grab) return;
		const grab = this.#grab;
		const items = this.#options.getItems();
		const ids = idsOf(items);
		if (isSameOrder(ids, grab.currentIds)) return;

		if (!ids.includes(grab.id)) {
			this.#release();
			this.#announce('Déplacement annulé');
			return;
		}

		const hasMoved = !isSameOrder(grab.originIds, grab.currentIds);
		const targetIndex = grab.currentIds.indexOf(grab.id);
		grab.originIds = ids;
		grab.currentIds = ids;
		if (!hasMoved) return;

		const reordered = [...items];
		const [grabbed] = reordered.splice(ids.indexOf(grab.id), 1);
		reordered.splice(targetIndex, 0, grabbed);
		grab.currentIds = idsOf(reordered);
		this.#options.setItems(reordered);
	}

	/** Met le DOM à jour tout de suite : un nœud déplacé peut perdre le focus, on le lui rend. */
	#render(items: T[], focusTarget: HTMLElement | null) {
		this.#isMovingNode = true;
		try {
			this.#options.setItems(items);
			flushSync();
			focusTarget?.focus();
			focusTarget?.scrollIntoView?.({ block: 'nearest' });
		} finally {
			this.#isMovingNode = false;
		}
	}

	#position(id: number): string {
		const items = this.#options.getItems();
		return `position ${items.findIndex((item) => item.id === id) + 1} sur ${items.length}`;
	}

	#announce(message: string) {
		// Un texte identique au précédent ne serait pas relu : une espace finale le rend différent.
		this.announcement = message === this.announcement ? `${message}\u00a0` : message;
	}
}
