// Remplace `$app/navigation`, que Vitest ne sait pas résoudre.
import { vi } from 'vitest';

export const goto = vi.fn(async () => {});
export const invalidateAll = vi.fn(async () => {});
