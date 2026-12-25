import { fail, redirect } from '@sveltejs/kit';
import { SESSION_COOKIE_MAX_AGE } from '$lib/server/session';
import type { Actions } from './$types';

export const actions: Actions = {
    default: async ({ request, cookies, fetch, url }) => {
        const data = await request.formData();
        const username = data.get('username')?.toString() || '';
        const password = data.get('password')?.toString() || '';

        const errors: Record<string, string> = {};

        const { validateUsername, validatePassword } = await import('$lib/validation');

        const usernameValidation = validateUsername(username);
        if (!usernameValidation.success) {
            errors.username = usernameValidation.error!;
        }

        const passwordValidation = validatePassword(password);
        if (!passwordValidation.success) {
            errors.password = passwordValidation.error!;
        }

        if (Object.keys(errors).length > 0) {
            return fail(400, {
                data: { username },
                errors
            });
        }

        const response = await fetch('/api/auth/signup', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ username, password })
        });

        const result = await response.json();
        if (!response.ok) {
            if (result.code === 'USERNAME_TAKEN') {
                return fail(409, { data: { username }, errors: { username: result.error } });
            }
            return fail(response.status, { data: { username }, error: result.error });
        }

        const cookieOptions = {
            path: '/',
            httpOnly: true,
            secure: process.env.NODE_ENV === 'production',
            maxAge: SESSION_COOKIE_MAX_AGE,
            sameSite: 'lax' as const
        };

        cookies.set('jwt_token', result.token, cookieOptions);

        if (result.refresh_token) {
            cookies.set('refresh_token', result.refresh_token, {
                ...cookieOptions,
                maxAge: SESSION_COOKIE_MAX_AGE
            });
        }

        if (result.bands && result.bands.length > 0) {
            cookies.set('user_bands', JSON.stringify(result.bands), cookieOptions);
            cookies.set('active_band_id', result.bands[0].id.toString(), cookieOptions);
        }

        const rawRedirectTo = url.searchParams.get('redirectTo');
        const redirectTo = rawRedirectTo?.startsWith('/') ? rawRedirectTo : '/dashboard';
        throw redirect(303, redirectTo);
    }
};