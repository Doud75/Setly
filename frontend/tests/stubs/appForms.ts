// Remplace `$app/forms`, que Vitest ne sait pas résoudre. Comme le vrai `enhance`,
// appelle la fonction de la page à chaque envoi ; le test décide quand répondre.
type Result = { type: string };
type Submit = (input: { cancel: () => void; formData: FormData }) => unknown;
type Respond = (options: { result: Result; update: () => Promise<void> }) => Promise<void>;

/** Envois non annulés. `respond` rejoue la réponse du serveur. */
export const submissions: { respond: (result?: Result) => Promise<void> }[] = [];

export function enhance(form: HTMLFormElement, submit?: Submit) {
	const onSubmit = (event: Event) => {
		event.preventDefault();
		let cancelled = false;
		const callback = submit?.({
			cancel: () => (cancelled = true),
			formData: new FormData(form)
		}) as Respond | undefined;
		if (!cancelled) {
			submissions.push({
				respond: async (result = { type: 'success' }) => callback?.({ result, update: async () => {} })
			});
		}
	};
	form.addEventListener('submit', onSubmit);
	return { destroy: () => form.removeEventListener('submit', onSubmit) };
}
