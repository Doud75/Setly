import path from 'node:path';
import { defaultClientConditions } from 'vite';
import { defineConfig } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';

export default defineConfig({
    plugins: [svelte({ hot: !process.env.VITEST })],
    test: {
        globals: true,
        environment: 'jsdom',
        include: ['tests/**/*.test.{js,ts}'],
    },
    resolve: {
        // Sans la condition `browser`, Vitest charge la version serveur de Svelte et `mount` est indisponible.
        conditions: [...defaultClientConditions],
        alias: {
            '$lib': path.resolve(__dirname, './src/lib'),
            '$env/dynamic/private': path.resolve(__dirname, './tests/server/privateEnvStub.ts')
        }
    }
});