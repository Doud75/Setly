import { confirmationFor, forgetUsedConfirmation } from '$lib/server/googleConfirmation';
import { beginPasskey, readBody } from '$lib/server/passkey';
import type { RequestHandler } from './$types';

export const POST: RequestHandler = async (event) => {
	const { name, current_password } = await readBody(event.request);
	const response = await beginPasskey(event, 'register', {
		name: String(name ?? ''),
		current_password: String(current_password ?? ''),
		...confirmationFor(event.cookies, 'passkey')
	});
	const code = response.ok ? undefined : (await response.clone().json()).code;
	forgetUsedConfirmation(event.cookies, 'passkey', { ok: response.ok, code });
	return response;
};
