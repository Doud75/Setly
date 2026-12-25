// @vitest-environment node
import type { RequestEvent } from '@sveltejs/kit';
import { describe, expect, it } from 'vitest';
import { extractSongData } from '../../src/lib/server/songActions';

function extract(fields: Record<string, string>) {
	const request = new Request('http://localhost/song/new', {
		method: 'POST',
		body: new URLSearchParams({ title: 'Chanson', ...fields })
	});
	return extractSongData({ request } as RequestEvent);
}

describe("énergie d'une chanson", () => {
	it.each(['calme', 'modéré', 'intense'])('transmet « %s »', async (energy) => {
		expect((await extract({ energy })).energy).toBe(energy);
	});

	it("vaut null quand l'option vide est choisie", async () => {
		expect((await extract({ energy: '' })).energy).toBeNull();
	});

	it('vaut null quand le champ est absent', async () => {
		expect((await extract({})).energy).toBeNull();
	});
});
