import { error, fail } from '@sveltejs/kit';
import { isEmailEnabled } from '$lib/server/email';
import type { Actions, PageServerLoad } from './$types';

export const load: PageServerLoad = async ({ fetch }) => {
	// Backend injoignable : la page reste, l'utilisateur pourra réessayer avec son lien.
	if ((await isEmailEnabled(fetch)) === false) throw error(404, 'Page introuvable.');
};

export const actions: Actions = {
	default: async ({ request, fetch }) => {
		const token = (await request.formData()).get('token')?.toString() ?? '';
		const response = await fetch('/api/auth/email/confirm', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ token })
		}).catch(() => null);
		if (response?.ok) return { confirmed: true };

		const result = await response?.json().catch(() => null);
		switch (result?.code) {
			case 'INVALID_EMAIL_TOKEN':
			case 'EMAIL_TAKEN':
				// Un nouvel essai donnerait le même résultat.
				return fail(response!.status, { error: String(result.error), final: true });
			case 'RATE_LIMITED':
				return fail(429, {
					error: 'Trop de tentatives. Patientez un instant avant de réessayer.',
					final: false
				});
			default:
				return fail(response?.status ?? 503, {
					error: "Impossible de confirmer l'adresse pour le moment. Réessayez plus tard.",
					final: false
				});
		}
	}
};
