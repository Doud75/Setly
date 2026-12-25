import { isGoogleEnabled } from '$lib/server/google';
import type { LayoutServerLoad } from './$types';

export const load: LayoutServerLoad = async ({ locals }) => {
    return {
        user: locals.user ?? null,
        googleEnabled: isGoogleEnabled()
    };
};
