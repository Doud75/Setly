import { error, fail } from '@sveltejs/kit';
import { isEmailEnabled } from '$lib/server/email';
import type { Actions, PageServerLoad } from './$types';

export const load: PageServerLoad = async ({ fetch }) => {
	if ((await isEmailEnabled(fetch)) === false) throw error(404, 'Page introuvable.');
};

export const actions: Actions = {
	default: async ({ request, fetch }) => {
		const identifier = String((await request.formData()).get('identifier') ?? '').trim();
		if (!identifier) {
			return fail(400, { identifier, error: "Saisissez votre nom d'utilisateur ou votre adresse email." });
		}
		const response = await fetch('/api/auth/password/forgot', {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ identifier })
		}).catch(() => null);
		if (response?.ok) return { requested: true };

		const result = await response?.json().catch(() => null);
		if (result?.code === 'RATE_LIMITED') {
			return fail(429, { identifier, error: 'Trop de demandes. Réessayez plus tard.' });
		}
		return fail(response?.status ?? 503, {
			identifier,
			error:
				result?.code === 'VALIDATION_FAILED'
					? "Vérifiez votre nom d'utilisateur ou votre adresse email."
					: 'Impossible de faire la demande pour le moment. Réessayez plus tard.'
		});
	}
};
