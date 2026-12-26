<script lang="ts">
	import { onMount } from 'svelte';
	import EmailPrompt from '$lib/components/account/EmailPrompt.svelte';
	import PasskeyPrompt from '$lib/components/account/PasskeyPrompt.svelte';
	import { isPasskeyPromptPending, takePasskeyPrompt } from '$lib/passkeyPrompt';

	let { missingEmail }: { missingEmail: boolean } = $props();

	// Une seule proposition à la fois. Celle de l'email, qui revient d'elle-même, laisse passer
	// celle d'une passkey, faite une seule fois.
	let shown = $state<'passkey' | 'email' | null>(null);

	onMount(() => {
		if (!isPasskeyPromptPending()) {
			shown = 'email';
			return;
		}
		void takePasskeyPrompt().then((accepted) => (shown = accepted ? 'passkey' : 'email'));
	});
</script>

{#if shown === 'passkey'}
	<PasskeyPrompt />
{:else if shown === 'email' && missingEmail}
	<EmailPrompt />
{/if}
