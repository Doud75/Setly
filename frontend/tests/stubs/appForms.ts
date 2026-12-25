// Remplace `$app/forms`, que Vitest ne sait pas résoudre. Comme le vrai `enhance`,
// appelle la fonction de la page à chaque envoi ; le test décide quand répondre.
type Submit = (input: { cancel: () => void }) => unknown;
type Respond = (options: { update: () => Promise<void> }) => Promise<void>;

/** Envois non annulés. `respond` rejoue la réponse du serveur. */
export const submissions: { respond: () => Promise<void> }[] = [];

export function enhance(form: HTMLFormElement, submit?: Submit) {
	const onSubmit = (event: Event) => {
		event.preventDefault();
		let cancelled = false;
		const callback = submit?.({ cancel: () => (cancelled = true) }) as Respond | undefined;
		if (!cancelled) {
			submissions.push({ respond: async () => callback?.({ update: async () => {} }) });
		}
	};
	form.addEventListener('submit', onSubmit);
	return { destroy: () => form.removeEventListener('submit', onSubmit) };
}
