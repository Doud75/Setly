---
title: "Tag d'énergie optionnel sur les chansons"
type: 'feature'
created: '2026-12-25'
status: 'done'
baseline_revision: '1efcbc4cff5806f4c0feca83f4af33a95224f1fd'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md']
warnings: []
deferred: ['Enregistrer une chanson depuis le formulaire web efface son instrumentation (défaut antérieur)']
---

<intent-contract>

## Intent

**Problem:** Rien n'indique l'intensité ressentie d'un morceau : le tempo seul ne permet pas d'équilibrer un set ni de retrouver les titres d'une ambiance.

**Approach:** Un champ `energy` optionnel sur les chansons, à trois valeurs (`calme`, `modéré`, `intense`), saisi dans le formulaire, affiché discrètement dans la bibliothèque et filtrable.

## Boundaries & Constraints

**Always:**
- Le champ est optionnel partout : `NULL` par défaut, jamais requis, et aucun écran ne change quand il est vide.
- Valeurs stockées et échangées : exactement `calme`, `modéré`, `intense`, garanties par un `CHECK` en base. Libellés affichés : « Calme », « Modéré », « Intense ».
- Une chaîne vide reçue par l'API vaut `NULL`.
- Migration numérotée `000013` : suite de `000012`, déjà sur `main`.

**Never:**
- Modifier les pages de setlist ou leurs réponses d'API : l'issue ne demande que la bibliothèque et le formulaire.
- Ajouter une dépendance ; lancer `npm run format`, Docker ou une suite E2E.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Sans énergie | Création ou modification, champ absent, null ou vide | Enregistré, `energy` null | Aucune erreur |
| Avec énergie | Une des trois valeurs | Enregistré et renvoyé par la création, la modification, le détail et la liste | Aucune erreur |
| Valeur inconnue | `energy: "fort"` | Rien n'est enregistré | 400 `VALIDATION_FAILED`, message en français |
| Retrait | Modification d'une chanson taguée avec l'option vide | `energy` redevient null | Aucune erreur |
| Bibliothèque | Chanson sans énergie | Aucun tag, aucun séparateur en trop | Aucune erreur |
| Filtre | Une énergie choisie | Seules ces chansons, groupées par album ; aucun album vide | Aucune erreur |
| Filtre sans résultat | Énergie qu'aucune chanson ne porte | Message propre au filtre, pas celui de la bibliothèque vide ; le filtre reste modifiable | Aucune erreur |
| Bibliothèque vide | Aucune chanson | Écran actuel inchangé, sans filtre | Aucune erreur |

</intent-contract>

## Code Map

- `backend/db/migrations/000006_add_archived_to_setlists.*.sql` -- modèle de migration d'ajout de colonne.
- `backend/api/model/song.go` -- `Song`.
- `backend/api/repository/song_repository.go` -- quatre requêtes listent leurs colonnes à la main : création, liste, détail, modification.
- `backend/api/service/song_service.go` -- `CreateSongPayload` (partagé avec la modification), `buildSong`, `Create`, `Update`.
- `backend/api/service/errors.go` -- `ValidationError`.
- `backend/api/handler/song_handler.go` -- `mapSongError` ne traduit pas encore `ValidationError` (voir `mapUserError`).
- `backend/api/service/song_service_test.go`, `backend/api/handler/error_mapping_test.go` -- modèles de tests.
- `backend/api/repository/setlist_repository_integration_test.go` -- modèle de test sur vraie base, ignoré sans base.
- `frontend/src/lib/types.ts` -- `Song`, `SongPayload`.
- `frontend/src/lib/server/songActions.ts` -- `extractSongData`, utilisé à la création et à la modification.
- `frontend/src/lib/components/song/SongForm.svelte` -- formulaire commun aux deux pages.
- `frontend/src/routes/(app)/song/+page.svelte` -- bibliothèque, `songsByAlbum`, ligne de métadonnées séparées par des puces.
- `frontend/tests/song/*.spec.ts` -- specs Playwright de la bibliothèque et du formulaire.
- `backend/postman/`, `backend/README.md` -- documentation de l'API, à mettre à jour si elle décrit les champs d'une chanson.

## Tasks & Acceptance

**Execution:**
- `backend/db/migrations/000013_add_energy_to_songs.{up,down}.sql` -- colonne nullable `energy` avec contrainte `CHECK`.
- Backend (modèle, repository, service, handler) -- lecture, écriture et validation du champ.
- Tests Go -- service (absent, vide, chaque valeur, inconnue, à la création et à la modification), traduction d'erreur, et repository en test d'intégration (écriture, relecture par le détail et la liste, retrait).
- `frontend/src/lib/types.ts`, `songActions.ts`, `SongForm.svelte` -- sélecteur avec option vide par défaut ; valeur existante présélectionnée en modification.
- `frontend/src/routes/(app)/song/+page.svelte` -- tag discret et filtre avec libellé accessible, « Toutes » par défaut.
- `frontend/tests/` -- test unitaire de `extractSongData` pour ce champ ; scénario Playwright : créer une chanson taguée, la voir, filtrer, retirer le tag. Écrit mais non lancé.
- `CHANGELOG.md` -- une ligne en français sous `## [Non publié]` → `### Ajouté`, avec le lien vers #90.

**Acceptance Criteria:**
- Given une chanson existante sans énergie, when elle est ouverte en modification et enregistrée sans toucher au champ, then elle reste sans énergie et rien d'autre ne change.

## Spec Change Log

## Review Triage Log

- Relecture du diff par l'agent principal, puis une relecture indépendante (cas limites, régressions, solidité des tests) au lieu des quatre habituelles, vu la taille du changement : aucun défaut introduit.
- Reporté : le formulaire web n'envoie pas `instrumentation`, donc l'enregistrement l'efface. Défaut antérieur ; seules les chansons créées par l'API sont concernées.

## Design Notes

- Le cache Redis de la liste peut contenir des chansons sans ce champ après le déploiement : elles se relisent avec `energy` null, et le cache expire en une heure.

## Verification

**Commands:**
- `cd backend && go build ./... && go vet ./...` -- expected: aucune erreur
- `make test-backend` et `make test-unit` -- expected: tous les tests passent
- `cd frontend && npm run check && npm run build` -- expected: 0 erreur
- `cd frontend && npx eslint <fichiers modifiés>` -- expected: aucune erreur nouvelle

## Auto Run Result

Statut : `done`. Tests Go, 77 tests Vitest, svelte-check et build passent en local. Le SQL et le scénario Playwright sont exécutés par la CI de la PR. Non vérifié : migration `down`, affichage à l'œil.
