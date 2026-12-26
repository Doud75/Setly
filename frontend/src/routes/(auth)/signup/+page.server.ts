import { fail, redirect } from '@sveltejs/kit';
import { isEmailEnabled } from '$lib/server/email';
import { safeRedirect } from '$lib/server/redirect';
import { setSessionCookies } from '$lib/server/session';
import type { Actions, PageServerLoad } from './$types';

export const load: PageServerLoad = async ({ fetch }) => ({
    emailEnabled: (await isEmailEnabled(fetch)) === true
});

export const actions: Actions = {
    default: async ({ request, cookies, fetch, url }) => {
        const data = await request.formData();
        const username = data.get('username')?.toString() || '';
        const password = data.get('password')?.toString() || '';
        const email = data.get('email')?.toString().trim() ?? '';

        const errors: Record<string, string> = {};

        const { validateUsername, validatePassword, validateEmail } = await import('$lib/validation');

        const usernameValidation = validateUsername(username);
        if (!usernameValidation.success) {
            errors.username = usernameValidation.error!;
        }

        const passwordValidation = validatePassword(password);
        if (!passwordValidation.success) {
            errors.password = passwordValidation.error!;
        }

        const emailValidation = email ? validateEmail(email) : { success: true };
        if (!emailValidation.success) {
            errors.email = emailValidation.error!;
        }

        if (Object.keys(errors).length > 0) {
            return fail(400, {
                data: { username, email },
                errors
            });
        }

        const response = await fetch('/api/auth/signup', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ username, password, ...(email && { email }) })
        });

        const result = await response.json();
        if (!response.ok) {
            if (result.code === 'USERNAME_TAKEN') {
                return fail(409, { data: { username, email }, errors: { username: result.error } });
            }
            return fail(response.status, { data: { username, email }, error: result.error });
        }

        setSessionCookies(cookies, result);
        throw redirect(303, safeRedirect(url.searchParams.get('redirectTo'), '/dashboard'));
    }
};