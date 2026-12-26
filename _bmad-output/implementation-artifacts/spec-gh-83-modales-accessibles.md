---
title: 'Accessibilité des modales : focus, clavier et rôle ARIA'
type: 'feature'
created: '2026-12-26'
status: 'done'
baseline_revision: '7610c19b46d17f27699120a6b646d21db9f10cf2'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md']
warnings: []
deferred: []
---

<intent-contract>

## Intent

**Problem:** Quand une modale est ouverte, le focus continue derrière elle. Au clavier ou avec un lecteur d'écran, rien n'indique où l'on se trouve.

**Approach:** Rendre `Modal.svelte` conforme au modèle « dialog » de l'ARIA APG, pour que toutes les modales du projet en héritent.

## Boundaries & Constraints

**Always:**
- `Tab` et `Maj+Tab` bouclent dans la modale, y compris quand son contenu change ou qu'aucun élément n'est focalisable.
- À l'ouverture, le focus va au premier élément interactif utile, sinon à la modale. Un focus déjà placé par le contenu est respecté.
- À la fermeture, le focus revient à l'élément déclencheur ; s'il n'existe plus, à un endroit sensé, sans erreur.
- `Escape` ferme la modale, mais n'entre pas en conflit avec ce qui l'utilise déjà (réordonnancement au clavier d'une setlist, menus).
- `role="dialog"`, `aria-modal="true"` et un nom accessible tiré du titre.
- La fermeture au clic sur l'arrière-plan reste identique. Une fermeture déjà bloquée pendant une action le reste au clavier.
- L'apparence ne change pas, hors indicateur de focus.

**Never:**
- Ajouter une dépendance, lancer Docker, une suite E2E ou `npm run format`.
- Modifier les autres tickets d'accessibilité (#84, libellés des boutons icône) ou refondre le système de modales.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior |
|----------|--------------|---------------------------|
| Tab depuis le dernier élément | Modale ouverte | Focus sur le premier |
| Maj+Tab depuis le premier, ou depuis la modale | Modale ouverte | Focus sur le dernier |
| Éléments désactivés ou masqués | — | Ignorés |
| Focus sorti de la modale (clic, script) | Puis Tab | Revient dans la modale |
| Escape | — | Fermée, focus rendu au déclencheur |
| Escape avec une saisie IME en cours | — | La modale reste ouverte |
| Déclencheur supprimé par l'action (suppression, par exemple) | Fermeture | Aucune erreur |
| Changement de page, modale ouverte | — | Aucun écouteur ni focus résiduel |

</intent-contract>

## Code Map

- `frontend/src/lib/components/ui/Modal.svelte`, `frontend/src/lib/stores/modalStore.ts`, `frontend/src/routes/+layout.svelte` -- la modale et son affichage.
- Appelants de `modalStore` et de `Modal`, et modales écrites à part (tableau de bord, « Mon Compte », page d'une setlist, par exemple) -- vérifier l'héritage ; signaler sans les refondre celles qui n'utilisent pas le composant.
- `frontend/tests/` -- modèles de tests Vitest et Playwright.
- `CHANGELOG.md`.

## Tasks & Acceptance

**Execution:**
- Composant, vérification des appelants, tests Vitest pour chaque ligne de la matrice, scénario Playwright au clavier écrit mais non lancé.
- `CHANGELOG.md` sous `## [Non publié]`, lien vers #83.

## Spec Change Log

## Review Triage Log

- 2026-12-26 : diff relu par l'agent principal, aucun point à corriger. Pas de relecture par un agent indépendant.

## Verification

- `make test-unit`, `cd frontend && npm run check && npm run build`, ESLint sur les fichiers modifiés -- expected: aucune erreur

## Auto Run Result

Statut : `done`. Toutes les modales utilisent `Modal.svelte` et héritent du comportement. 203 tests Vitest, svelte-check, build et ESLint passent ; parcours clavier essayé dans Chromium sans backend. Scénario Playwright laissé à la CI. Safari et lecteurs d'écran non testés.
