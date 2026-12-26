<script lang="ts">
    import { untrack, type Snippet } from "svelte";
    import { getTabbable, rememberFocus } from "$lib/utils/focus";

    let {
        isOpen,
        onClose,
        restoreFocus,
        children
    }: {
        isOpen: boolean;
        onClose: () => void;
        /** Rend le focus à la fermeture. Par défaut : à l'élément qui l'avait à l'ouverture. */
        restoreFocus?: () => void;
        children: Snippet;
    } = $props();

    const uid = $props.id();

    let dialog = $state<HTMLElement>();
    let titleId = $state<string>();
    let giveFocusBack: (() => void) | undefined;

    // Avant la mise à jour du DOM : le contenu de la modale n'a pas encore pu prendre le focus.
    $effect.pre(() => {
        if (isOpen) giveFocusBack ??= untrack(() => restoreFocus) ?? rememberFocus();
    });

    // Pas dans un nettoyage d'effet : quand la page change, c'est SvelteKit qui place le focus.
    $effect(() => {
        if (isOpen) return;
        giveFocusBack?.();
        giveFocusBack = undefined;
    });

    $effect(() => {
        if (!dialog) return;
        const element = dialog;

        const updateTitle = () => {
            const title = element.querySelector("h1, h2, h3, h4, h5, h6");
            if (title) title.id ||= `${uid}-title`;
            titleId = title?.id;
        };
        updateTitle();
        const observer = new MutationObserver(updateTitle);
        observer.observe(element, { childList: true, subtree: true });

        if (!element.contains(document.activeElement)) {
            const tabbable = getTabbable(element);
            (tabbable.find((node) => node.autofocus) ?? tabbable[0] ?? element).focus();
        }

        // Sur le document : le focus peut être sorti de la modale. En phase de remontée : ce qui
        // utilise déjà la touche dans le contenu passe avant.
        document.addEventListener("keydown", onKeydown);
        return () => {
            observer.disconnect();
            document.removeEventListener("keydown", onKeydown);
        };
    });

    function onKeydown(event: KeyboardEvent) {
        if (event.defaultPrevented) return;

        if (event.key === "Escape") {
            // Échap annule d'abord la saisie IME ; Safari ne la signale que par le code 229.
            if (event.isComposing || event.keyCode === 229) return;
            event.preventDefault();
            onClose();
        } else if (event.key === "Tab" && !event.ctrlKey && !event.altKey && !event.metaKey) {
            keepTabInside(event);
        }
    }

    /** N'intervient qu'aux extrémités : entre les deux, le navigateur déplace le focus lui-même. */
    function keepTabInside(event: KeyboardEvent) {
        if (!dialog) return;
        const tabbable = getTabbable(dialog);
        const active = document.activeElement;

        if (active && active !== dialog && dialog.contains(active)) {
            const direction = event.shiftKey
                ? Node.DOCUMENT_POSITION_PRECEDING
                : Node.DOCUMENT_POSITION_FOLLOWING;
            if (tabbable.some((node) => active.compareDocumentPosition(node) & direction)) return;
        }

        event.preventDefault();
        (tabbable.at(event.shiftKey ? -1 : 0) ?? dialog).focus();
    }
</script>

{#if isOpen}
    <div
            class="fixed inset-0 z-50 flex items-center justify-center bg-black/50"
            role="presentation"
            onclick={(event) => event.target === event.currentTarget && onClose()}
    >
        <div
                bind:this={dialog}
                class="w-full max-w-lg rounded-xl bg-white p-6 shadow-xl dark:bg-slate-800 max-h-[90vh] overflow-y-auto"
                role="dialog"
                aria-modal="true"
                aria-labelledby={titleId}
                tabindex="-1"
        >
            {@render children()}
        </div>
    </div>
{/if}
