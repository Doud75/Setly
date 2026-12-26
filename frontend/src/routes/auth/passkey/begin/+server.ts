import { beginPasskey } from '$lib/server/passkey';
import type { RequestHandler } from './$types';

export const POST: RequestHandler = (event) => beginPasskey(event, 'login');
