---
title: 'Réordonner une setlist au clavier (mode déplacement)'
type: 'feature'
created: '2026-12-25'
status: 'done'
baseline_revision: '5e8ddd09151d67483e3b9a7226e61c1cad564ded'
review_loop_iteration: 0
followup_review_recommended: true
context: ['{project-root}/CLAUDE.md']
warnings: []
deferred:
  - "Échec d'enregistrement de l'ordre : ni annonce ni retour à l'ordre enregistré (souris et clavier)"
  - "Enregistrements d'ordre rapprochés non sérialisés"
  - "Nom accessible identique pour toutes les poignées"
---

<intent-contract>

## Intent

**Problem:** Réordonner une setlist sans souris n'est pas praticable : le mode clavier intégré à `svelte-dnd-action` annonce en anglais, enregistre l'ordre à chaque flèche et ne sait pas revenir à l'ordre d'origine.

**Approach:** Un mode déplacement au clavier sur la poignée existante : Espace ou Entrée saisit, les flèches haut/bas déplacent, Espace ou Entrée dépose, Échap annule. Chaque étape est annoncée en français, et l'ordre n'est enregistré qu'au dépôt.

## Boundaries & Constraints

**Always:**
- Même appel d'enregistrement que le glisser-déposer actuel (`?/updateOrder`), une seule fois, au dépôt, et seulement si l'ordre a changé.
- Le focus reste sur la poignée de l'élément pendant tout le déplacement, après le dépôt (enregistrement terminé compris) et après une annulation.
- Perdre le focus ou commencer un glisser à la souris pendant une saisie annule le déplacement et restaure l'ordre d'origine : rien n'est enregistré sans dépôt explicite.
- Le glisser-déposer souris et tactile, y compris l'appui long sur mobile, fonctionne comme avant.
- L'`aria-label` « Glisser pour réorganiser » de la poignée est conservé : les tests Playwright s'en servent comme sélecteur.
- Même comportement dans les deux listes réordonnables : page de setlist et aperçu de la page d'ajout.

**Never:**
- Ajouter une dépendance, remplacer `svelte-dnd-action` ou modifier le backend.
- Lancer `npm run format` (il reformaterait des fichiers sans rapport) ou une suite E2E.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Saisir | Espace ou Entrée sur une poignée | Annonce « Morceau X saisi, position 3 sur 12 » ; rien n'est enregistré | Aucune erreur |
| Déplacer | Flèche bas ou haut, élément saisi | L'élément change de place, annonce « Morceau X déplacé en position 4 sur 12 » | Aucune erreur |
| Bord de liste | Flèche haut en première position, ou bas en dernière | Ordre inchangé, annonce que l'élément est déjà en première ou dernière position | Aucune erreur |
| Déposer | Espace ou Entrée, ordre changé | Un enregistrement avec le nouvel ordre, annonce « Morceau X déposé en position 4 sur 12 » | Échec d'enregistrement : comme le glisser-déposer actuel |
| Déposer sur place | Espace ou Entrée, ordre inchangé | Aucun enregistrement, dépôt annoncé | Aucune erreur |
| Annuler | Échap après des déplacements | Ordre d'origine rétabli, aucun enregistrement, annulation annoncée | Aucune erreur |
| Quitter | Tab ou clic ailleurs pendant une saisie | Identique à Annuler, sans reprendre le focus | Aucune erreur |
| Non saisi | Flèches ou Échap sans saisie | Comportement normal du navigateur | Aucune erreur |
| Interlude | Élément de type interlude | Annonces avec « Interlude X » | Aucune erreur |

</intent-contract>

## Code Map

- `frontend/src/routes/(app)/setlist/[id]/+page.svelte:60-70,238-256` -- `items` est un `$derived` réassignable ; `handleDndFinalize` soumet `#order-form` ; zone `dragHandleZone` sur le `ul`.
- `frontend/src/lib/components/setlist/SetlistItem.svelte:18-40` -- poignée (`longPressDragHandle` puis `dragHandle`), dans un `li` ; utilisé seulement par la page de setlist.
- `frontend/src/lib/components/setlist/SetlistPreview.svelte` -- seconde liste réordonnable, même mécanique, formulaire propre.
- `frontend/node_modules/svelte-dnd-action/src/wrappers/withDragHandles.js` -- `dragHandle` pose `role="button"`, gère `tabIndex` et écoute `keydown` (phase de bouillonnement) pour activer le mode clavier de la librairie.
- `frontend/node_modules/svelte-dnd-action/src/keyboardAction.js` -- mode clavier de la librairie, à neutraliser : écouteurs `keydown` sur chaque `li`, annonces en anglais, `finalize` à chaque flèche.
- `frontend/src/lib/components/ui/Toast.svelte:18` -- exemple de région `aria-live` existante.
- `frontend/tests/setlist/detail.spec.ts`, `frontend/tests/setlist/add.spec.ts` -- specs Playwright, modèles pour le nouveau scénario.
- `frontend/vitest.config.ts` -- tests unitaires dans `tests/**/*.test.ts`, jsdom, plugin Svelte actif (les modules `.svelte.ts` sont compilés).

## Tasks & Acceptance

**Execution:**
- `frontend/src/lib/utils/keyboardReorder.svelte.ts` -- contrôleur partagé : état (élément saisi, ordre d'origine, annonce), gestion des touches, du focus et de l'annulation, avec lecture/écriture de la liste et enregistrement fournis par l'appelant.
- `frontend/src/lib/components/setlist/SetlistItem.svelte`, `frontend/src/routes/(app)/setlist/[id]/+page.svelte` -- brancher le contrôleur : touches interceptées en phase de capture avant la librairie, `aria-pressed` et repère visuel sur l'élément saisi, consigne d'utilisation en français reliée par `aria-describedby`, région `aria-live` visuellement masquée.
- `frontend/src/lib/components/setlist/SetlistPreview.svelte` -- même branchement.
- Les deux zones -- `autoAriaDisabled: true` et `zoneTabIndex: -1`, pour retirer les annonces anglaises et l'arrêt de tabulation inutile sur le `ul`.
- `frontend/tests/lib/utils/keyboardReorder.test.ts` -- couvrir chaque ligne de la matrice.
- `frontend/tests/setlist/detail.spec.ts` -- scénario Playwright : saisir, déplacer, déposer, recharger et vérifier l'ordre ; puis annuler avec Échap. Écrit mais non lancé.
- `CHANGELOG.md` -- une ligne en français sous `## [Non publié]` → `### Ajouté`, avec le lien vers l'issue #85.

**Acceptance Criteria:**
- Given un lecteur d'écran, when un élément est saisi, déplacé, déposé ou annulé, then chaque étape est annoncée en français et aucune annonce anglaise de la librairie ne subsiste.
- Given un dépôt au clavier, when l'enregistrement se termine et que la page se rafraîchit, then la poignée de l'élément a toujours le focus et l'ordre persiste après rechargement.

## Spec Change Log

## Review Triage Log

### Passe 1 (2026-12-25) : aveugle, cas limites, trous de vérification, intention

Corrigé (patch) :
- medium : fin d'un enregistrement pendant une nouvelle saisie : `relatedTarget` vaut `body`, la saisie était annulée ; le test simulait mal la remise à zéro du focus.
- medium : une touche sur une autre poignée agissait sur l'élément saisi.
- medium : activation par une technologie d'assistance (clic synthétique) sans effet.
- medium : des données rechargées pendant une saisie étaient écrasées par l'ancien ordre local ; un élément ajouté partait en fin de liste.
- medium : câblage clavier de la page d'ajout et enregistrement après un glisser à la souris non testés.
- low : changement de fenêtre annulant la saisie ; Ctrl/Alt/Maj + Espace saisissant l'élément ; conditions Vite par défaut remplacées dans Vitest ; garde du glisser en cours, flèches modifiées et attributs ARIA non testés ; assertions Playwright sans nouvelle tentative.

Reporté (defer) :
- medium : un enregistrement refusé n'est ni annoncé ni annulé à l'écran. Déjà le cas du glisser-déposer, et parité voulue par le contrat.
- low : deux enregistrements rapprochés ne sont pas sérialisés (préexistant).
- low : toutes les poignées ont le même nom accessible (libellé conservé par le contrat).
- low : page d'ajout, élément pas encore enregistré avec un identifiant temporaire (préexistant avec la souris).
- low : `data-item-id` écrit dans l'attribut `class` de `SetlistItem` (préexistant).

Rejeté (reject) :
- low : focus rendu après un clic dans le vide pendant un enregistrement : sans conséquence.
- low : balisage dupliqué entre les deux listes : elles l'étaient déjà.
- low : raccourcis Début/Fin : hors de la décision de l'issue.

### Passe 2 (2026-12-25) : relecture de suivi

Aucun défaut à corriger. Cas rare accepté : si un autre membre enregistre exactement l'ordre en cours de construction, Échap affiche l'ancien ordre jusqu'au rechargement ; rien de faux n'est enregistré.

## Design Notes

- `use:enhance` applique le résultat puis peut déplacer le focus sur `body` : vérifier le comportement de SvelteKit et rétablir le focus après `update()` si nécessaire, sans le reprendre à un autre élément choisi entre-temps par l'utilisateur.
- L'`input` caché suit `items` : attendre `tick()` avant de soumettre, sinon l'ancien ordre partirait.
- Déplacer un nœud dans le DOM peut lui faire perdre le focus : ne pas confondre cette perte avec un départ de l'utilisateur.

## Verification

**Commands:**
- `cd frontend && npm run check && npm run build` -- expected: 0 erreur
- `make test-unit` -- expected: tous les tests passent
- `cd frontend && npx eslint <fichiers modifiés>` -- expected: aucune erreur nouvelle

## Auto Run Result

**Statut :** done

Mode déplacement au clavier dans les deux listes réordonnables, avec un contrôleur partagé `KeyboardReorder` qui remplace le mode clavier de `svelte-dnd-action`.

**Vérifications :** `make test-unit` (56 tests), `npm run check` (0 erreur), `npm run build` et ESLint sur les fichiers touchés passent. Playwright écrit mais non lancé (CI).

**Risques restants :** aucun lecteur d'écran réel ni appareil tactile testé.
