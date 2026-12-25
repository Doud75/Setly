import { redirect } from '@sveltejs/kit';
import { SESSION_COOKIE_MAX_AGE } from '$lib/server/session';
import type { Actions } from './$types';

export const actions: Actions = {
    default: async ({ request, cookies }) => {
        const formData = await request.formData();
        const bandId = formData.get('bandId')?.toString();

        if (bandId) {
            cookies.set('active_band_id', bandId, {
                path: '/',
                httpOnly: true,
                secure: process.env.NODE_ENV === 'production',
                maxAge: SESSION_COOKIE_MAX_AGE,
                sameSite: 'lax'
            });
        }

        throw redirect(303, '/');
    }
};