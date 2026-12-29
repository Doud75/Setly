import { flushSync, mount, unmount } from 'svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';
import Kbd from '$lib/components/ui/Kbd.svelte';

describe('Kbd', () => {
	afterEach(() => {
		vi.restoreAllMocks();
	});

	it.each([
		['MacIntel', '⌘B', 'Commande B'],
		['iPad', '⌘B', 'Commande B'],
		['Win32', 'Ctrl+B', 'Contrôle B'],
		['Linux x86_64', 'Ctrl+B', 'Contrôle B'],
		['', 'Ctrl+B', 'Contrôle B']
	])('displays the shortcut on platform "%s"', async (platform, shortcut, description) => {
		vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform);
		const component = mount(Kbd, { target: document.body, props: { letter: 'B' } });
		try {
			flushSync();
			const key = document.querySelector('kbd')!;
			expect(key.querySelector('[aria-hidden]')?.textContent).toBe(shortcut);
			expect(key.querySelector('.sr-only')?.textContent).toBe(description);
		} finally {
			await unmount(component);
		}
	});
});
