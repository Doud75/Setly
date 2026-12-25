<script lang="ts">
	import { dragHandle, dragHandleZone } from 'svelte-dnd-action';
	import type { SetlistItem } from '$lib/types';
	import { KeyboardReorder } from '$lib/utils/keyboardReorder.svelte';

	type Item = Pick<SetlistItem, 'id' | 'item_type' | 'title'>;

	let { data, onSave, onDndEvent } = $props<{
		data: { items: Item[] };
		onSave: (submittedIds: string) => void;
		onDndEvent: () => void;
	}>();

	let items: Item[] = $derived(data.items);
	let orderInput = $state<HTMLInputElement>();

	const reorder = new KeyboardReorder<Item>({
		getItems: () => items,
		setItems: (newItems) => (items = newItems),
		save: () => onSave(orderInput!.value)
	});

	export const keepFocus = (update: () => Promise<void>) => reorder.keepFocus(update);
</script>

<input bind:this={orderInput} type="hidden" value={JSON.stringify(items.map((item) => item.id))} />
<div data-testid="announcement">{reorder.announcement}</div>
<ul
	use:dragHandleZone={{ items, autoAriaDisabled: true, zoneTabIndex: -1 }}
	onconsider={onDndEvent}
	onfinalize={onDndEvent}
>
	{#each items as item (item.id)}
		<li>
			<div
				use:dragHandle
				use:reorder.handle={item}
				role="button"
				tabindex="0"
				data-id={item.id}
				aria-label={item.title}
				aria-pressed={reorder.grabbedId === item.id}
			></div>
		</li>
	{/each}
</ul>
<button data-testid="outside">Ailleurs</button>
