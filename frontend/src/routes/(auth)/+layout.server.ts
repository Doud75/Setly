import { isGoogleEnabled } from '$lib/server/google';
import type { LayoutServerLoad } from './$types';

export const load: LayoutServerLoad = () => ({ googleEnabled: isGoogleEnabled() });
