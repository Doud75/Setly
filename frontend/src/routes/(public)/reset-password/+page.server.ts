import { fail, redirect } from '@sveltejs/kit';
import { readFeatures } from '$lib/server/features';
import { setSessionCookies } from '$lib/server/session';
import { validatePassword } from '$lib/validation';
import type { Actions, PageServerLoad } from './$types';

// La page existe même sans emails : le lien peut venir de la commande du serveur.
export const load: PageServerLoad = async ({ fetch, setHeaders }) => {
	setHeaders({ 'Referrer-Policy': 'no-referrer', 'Cache-Control': 'no-store' });
	return { canRequestLink: (await readFeatures(fetch))?.email === true };
};

const refuse = (status: number, error: string, final = false) => fail(status, { error, final });

export const actions: Actions = {
	default: async ({ request, fetch, cookies }) => {
		const data = await request.formData();
		const password = String(data.get('new_password') ?? '');
		if (password !== data.get('confirm_password')) {
			return refuse(400, 'Les mots de passe ne correspondent pas.');
		}
		const validation = validatePassword(password);
		if (!validation.success) return refuse(400, validation.error!);

		const response = await fetch('/api/auth/password/reset', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ token: String(data.get('token') ?? ''), new_password: password })
		}).catch(() => null);
		const result = await response?.json().catch(() => null);
		if (response?.ok) {
			// Le mot de passe a changé : sans session lisible, il reste à se connecter.
			if (!result?.token) throw redirect(303, '/login?password=changed');
			setSessionCookies(cookies, result);
			throw redirect(303, '/');
		}
		switch (result?.code) {
			case 'INVALID_PASSWORD_RESET':
				return refuse(response!.status, String(result.error), true);
			case 'VALIDATION_FAILED':
				return refuse(response!.status, String(result.error));
			case 'RATE_LIMITED':
				return refuse(429, 'Trop de tentatives. Patientez un instant avant de réessayer.');
			default:
				return refuse(
					response?.status ?? 503,
					'Impossible de changer le mot de passe pour le moment. Réessayez plus tard.'
				);
		}
	}
};
