const CANDIDATES =
	'a[href], button, input, select, textarea, summary, iframe, [contenteditable], [tabindex]';

function isHidden(element: HTMLElement): boolean {
	if (getComputedStyle(element).visibility === 'hidden') return true;
	for (let node: Element | null = element; node; node = node.parentElement) {
		if (getComputedStyle(node).display === 'none') return true;
		const parent = node.parentElement;
		if (parent?.matches('details:not([open])') && !node.matches('summary')) return true;
	}
	return false;
}

/** Dans un groupe de boutons radio, `Tab` ne s'arrête que sur celui qui est coché. */
function isSkippedRadio(element: HTMLElement, all: HTMLElement[]): boolean {
	if (!(element instanceof HTMLInputElement) || element.type !== 'radio') return false;
	if (element.checked || !element.name) return false;
	return all.some(
		(other) =>
			other instanceof HTMLInputElement &&
			other.type === 'radio' &&
			other.checked &&
			other.name === element.name &&
			other.form === element.form
	);
}

/** Éléments de `container` que la touche `Tab` atteint, dans l'ordre du document. */
export function getTabbable(container: HTMLElement): HTMLElement[] {
	const reachable = [...container.querySelectorAll<HTMLElement>(CANDIDATES)].filter(
		(element) =>
			element.tabIndex >= 0 &&
			!element.matches(':disabled') &&
			!element.closest('[inert]') &&
			!isHidden(element)
	);
	return reachable.filter((element) => !isSkippedRadio(element, reachable));
}

/**
 * Retient l'élément qui a le focus et renvoie de quoi le lui rendre. S'il a disparu ou n'est plus
 * activable, le focus va au plus proche voisin restant : le bouton d'un menu refermé, par exemple.
 */
export function rememberFocus(): () => void {
	const origin = document.activeElement;
	// Relevés maintenant : une fois l'élément retiré du document, on ne peut plus remonter jusqu'à eux.
	const ancestors: HTMLElement[] = [];
	for (
		let node = origin?.parentElement;
		node && node !== document.body;
		node = node.parentElement
	) {
		ancestors.push(node);
	}

	return () => {
		if (!(origin instanceof HTMLElement) || origin === document.body) return;
		if (origin.isConnected) {
			origin.focus();
			if (document.activeElement === origin) return;
		}
		for (const ancestor of ancestors) {
			const neighbour = ancestor.isConnected && getTabbable(ancestor)[0];
			if (neighbour) {
				neighbour.focus();
				return;
			}
		}
	};
}
