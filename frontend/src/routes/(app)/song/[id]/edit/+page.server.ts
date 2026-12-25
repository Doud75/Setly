import { fail, redirect } from '@sveltejs/kit';
import type { Actions } from './$types';
import {extractSongData} from "$lib/server/songActions";
import { safeRedirect } from '$lib/server/redirect';

export const actions: Actions = {
    default: async (event) => {
        const { fetch, params, request } = event;
        const { id } = params;
        const formData = await request.formData();
        const payload = await extractSongData(event, formData);

        const response = await fetch(`/api/song/${id}`, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload)
        });

        if (!response.ok) {
            const result = await response.json();
            return fail(response.status, { error: result.error });
        }

        throw redirect(303, safeRedirect(formData.get('from'), '/song'));
    }
};