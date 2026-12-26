// Remplace `$app/navigation`, que Vitest ne sait pas résoudre.
import { onMount } from 'svelte';

const callbacks = new Set<() => void>();

export function beforeNavigate(callback: () => void) {
	onMount(() => {
		callbacks.add(callback);
		return () => callbacks.delete(callback);
	});
}

/** Annonce un changement de page, comme SvelteKit avant de remplacer la page courante. */
export const startNavigation = () => callbacks.forEach((callback) => callback());
