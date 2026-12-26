import { fail, redirect } from '@sveltejs/kit';
import { readFeatures } from '$lib/server/features';
import { safeRedirect } from '$lib/server/redirect';
import { setSessionCookies } from '$lib/server/session';
import type { Actions, PageServerLoad } from './$types';

export const load: PageServerLoad = async ({ fetch }) => {
    const features = await readFeatures(fetch);
    return { passkeyEnabled: features?.passkey === true, emailEnabled: features?.email === true };
};

export const actions: Actions = {
    default: async ({ request, cookies, fetch, url }) => {
        const contentType = request.headers.get('content-type') || '';
        if (!contentType.includes('application/x-www-form-urlencoded') && !contentType.includes('multipart/form-data')) {
            return fail(415, { error: 'Format de requête invalide (attendu: form-data ou urlencoded)' });
        }

        const data = await request.formData();
        const username = data.get('username');
        const password = data.get('password');

        const response = await fetch('/api/auth/login', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ username, password })
        });

        const result = await response.json();
        if (!response.ok) {
            return fail(response.status, { error: result.error, code: result.code });
        }

        setSessionCookies(cookies, result);
        throw redirect(303, safeRedirect(url.searchParams.get('redirectTo')));
    }
};