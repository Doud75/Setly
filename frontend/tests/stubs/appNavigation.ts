// Remplace `$app/navigation`, que Vitest ne sait pas résoudre.
import { onMount } from 'svelte';
import { vi } from 'vitest';

export const goto = vi.fn(async () => {});
export const invalidateAll = vi.fn(async () => {});

const callbacks = new Set<() => void>();

export function beforeNavigate(callback: () => void) {
	onMount(() => {
		callbacks.add(callback);
		return () => callbacks.delete(callback);
	});
}

/** Annonce un changement de page, comme SvelteKit avant de remplacer la page courante. */
export const startNavigation = () => callbacks.forEach((callback) => callback());
