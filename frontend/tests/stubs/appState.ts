// Remplace `$app/state`, que Vitest ne sait pas résoudre. Les tests changent `page.url`.
export const page = { url: new URL('http://localhost/') };
