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
            '$app/environment': path.resolve(__dirname, './tests/stubs/appEnvironment.ts'),
            '$app/forms': path.resolve(__dirname, './tests/stubs/appForms.ts'),
            '$app/navigation': path.resolve(__dirname, './tests/stubs/appNavigation.ts'),
            '$app/state': path.resolve(__dirname, './tests/stubs/appState.ts'),
            '$app/stores': path.resolve(__dirname, './tests/stubs/appStores.ts'),
            '$env/dynamic/private': path.resolve(__dirname, './tests/server/privateEnvStub.ts')
        }
    }
});