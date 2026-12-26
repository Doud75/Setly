import { env } from '$env/dynamic/private';

/** Même règle que le backend (`Config.EmailEnabled`) : les deux lisent le même `.env`. */
export function isEmailEnabled(): boolean {
	return Boolean(
		env.SMTP_HOST &&
		env.SMTP_PORT &&
		env.SMTP_USERNAME &&
		env.SMTP_PASSWORD &&
		env.SMTP_FROM &&
		env.ORIGIN
	);
}
