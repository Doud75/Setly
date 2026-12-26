// Remplace `$app/stores`, que Vitest ne sait pas résoudre.
import { readable } from 'svelte/store';

export const navigating = readable(null);
export const page = readable({ url: new URL('http://localhost/'), params: {}, data: {} });
