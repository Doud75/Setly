// @vitest-environment node
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

type Listener = (event: unknown) => void;

const ORIGIN = 'http://localhost';
let listeners: Record<string, Listener>;
let stores: Map<string, Map<string, Response>>;
let online: boolean;

function openCache(name: string) {
	if (!stores.has(name)) stores.set(name, new Map());
	const store = stores.get(name)!;
	const urlOf = (key: string | Request) =>
		typeof key === 'string' ? new URL(key, ORIGIN).href : key.url;
	return {
		put: async (key: string | Request, response: Response) => void store.set(urlOf(key), response),
		match: async (key: string | Request) => store.get(urlOf(key)),
		keys: async () => [...store.keys()].map((url) => ({ url })),
		delete: async (key: string | Request) => store.delete(urlOf(key))
	};
}

const cached = () => [...stores.values()].flatMap((store) => [...store.keys()]);

beforeEach(async () => {
	listeners = {};
	stores = new Map();
	online = true;
	vi.stubGlobal('self', {
		location: { origin: ORIGIN },
		clients: { claim: vi.fn() },
		addEventListener: (type: string, listener: Listener) => (listeners[type] = listener)
	});
	vi.stubGlobal('caches', {
		open: async (name: string) => openCache(name),
		keys: async () => [...stores.keys()],
		delete: async (name: string) => stores.delete(name),
		match: async () => undefined
	});
	vi.stubGlobal(
		'fetch',
		vi.fn(async () => {
			if (!online) throw new Error('hors ligne');
			return new Response('ok');
		})
	);
	vi.resetModules();
	// Chemin variable : sinon TypeScript applique à tous les tests les types du service worker.
	const worker = '../../src/service-worker.ts';
	await import(/* @vite-ignore */ worker);
});
afterEach(() => vi.unstubAllGlobals());

/** Retourne la réponse du service worker, ou undefined s'il laisse faire le navigateur. */
async function visit(path: string, mode = 'navigate'): Promise<Response | undefined> {
	const respondWith = vi.fn();
	listeners.fetch({ request: { method: 'GET', mode, url: ORIGIN + path }, respondWith });
	return respondWith.mock.calls[0]?.[0];
}

it('garde les pages ordinaires', async () => {
	await visit('/song');
	await visit('/song/__data.json', 'cors');
	await visit('/api/song', 'cors');
	await visit('/settings/accounting');
	expect(cached()).toEqual(
		['/song', '/song/__data.json', '/settings/accounting', '/api/song'].map((p) => ORIGIN + p)
	);
});

// La clé du cache serait l'URL de la requête, fragment et token compris.
it.each(['/confirm-email', '/reset-password'])('ne touche pas à la page %s', async (path) => {
	expect(await visit(`${path}#TOKEN`)).toBeUndefined();
	expect(await visit(`${path}/__data.json`, 'cors')).toBeUndefined();
	expect(cached()).toEqual([]);
});

it.each([
	['/settings/account', 'navigate'],
	['/settings/account?google=linked#email', 'navigate'],
	['/settings/account/__data.json?x-sveltekit-invalidated=001', 'cors'],
	['/api/user/email', 'cors'],
	['/api/user/passkeys', 'cors']
])('ne garde jamais %s', async (path, mode) => {
	expect(await (await visit(path, mode))?.text()).toBe('ok');
	expect(cached()).toEqual([]);
});

it('hors ligne, « Mon Compte » mène à la page de repli', async () => {
	online = false;
	expect((await visit('/settings/account'))?.headers.get('location')).toBe(`${ORIGIN}/offline`);
	expect(await (await visit('/settings/account/__data.json', 'cors'))?.json()).toMatchObject({
		location: '/offline'
	});
});

it("supprime l'adresse gardée par une version précédente, et rien d'autre", async () => {
	for (const [name, path] of [
		['pages-v2', '/settings/account'],
		['pages-v2', '/settings/account?google=linked'],
		['pages-v2', '/settings/account/__data.json?x-sveltekit-invalidated=001'],
		['api-v1', '/api/user/email'],
		['pages-v2', '/setlist/1'],
		['api-v1', '/api/song'],
		['pages-v1', '/ancien']
	]) {
		await openCache(name).put(path, new Response('zoe@exemple.test'));
	}
	let activated: Promise<unknown> | undefined;
	listeners.activate({ waitUntil: (promise: Promise<unknown>) => (activated = promise) });
	await activated;
	expect(cached().sort()).toEqual([`${ORIGIN}/api/song`, `${ORIGIN}/setlist/1`]);
});
