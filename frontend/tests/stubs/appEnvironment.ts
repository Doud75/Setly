// Remplace `$app/environment`, que Vitest ne sait pas résoudre.
export const browser = typeof window !== 'undefined';
