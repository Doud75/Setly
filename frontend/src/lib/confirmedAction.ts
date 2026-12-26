/**
 * Actions qu'un compte sans mot de passe confirme avec Google, et la section de « Mon Compte »
 * où elles se font.
 */
export const CONFIRMED_ACTIONS = {
	password: 'password',
	passkey: 'passkeys',
	email: 'email'
} as const;

export type ConfirmedAction = keyof typeof CONFIRMED_ACTIONS;

export function isConfirmedAction(value: unknown): value is ConfirmedAction {
	return typeof value === 'string' && Object.hasOwn(CONFIRMED_ACTIONS, value);
}
