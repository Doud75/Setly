<script lang="ts">
	let visible = $state(true);
	const hide = () => (visible = false);
</script>

{#if visible}
	<aside
		aria-label="Passkey"
		class="border-b border-indigo-200 bg-indigo-50 dark:border-indigo-900 dark:bg-indigo-950"
	>
		<div
			class="container mx-auto flex items-center justify-between gap-4 px-4 py-3 text-sm text-indigo-900 sm:px-6 dark:text-indigo-100"
		>
			<p>
				Activer Face ID / empreinte pour la prochaine fois ?
				<a href="/settings/account#passkeys" onclick={hide} class="font-semibold underline"
					>Ajouter une passkey</a
				>
			</p>
			<button
				type="button"
				onclick={hide}
				class="shrink-0 rounded-md px-3 py-2 font-semibold hover:bg-indigo-100 dark:hover:bg-indigo-900"
			>
				Non merci
			</button>
		</div>
	</aside>
{/if}
