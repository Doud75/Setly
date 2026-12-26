import { beginPasskey, readBody } from '$lib/server/passkey';
import type { RequestHandler } from './$types';

export const POST: RequestHandler = async (event) => {
	const { name, current_password } = await readBody(event.request);
	return beginPasskey(event, 'register', {
		name: String(name ?? ''),
		current_password: String(current_password ?? '')
	});
};
