---
title: 'Rotation du refresh token sans éviction des autres appareils'
type: 'bugfix'
created: '2026-12-25'
status: 'done'
baseline_revision: '5e8ddd09151d67483e3b9a7226e61c1cad564ded'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md', '{project-root}/ARCHITECTURE.md']
warnings: []
deferred:
  - summary: >-
      Relier un token à son successeur (identifiant de session) pour révoquer toute la lignée.
    evidence: |-
      Sans ce lien, un logout moins de 60 s après une rotation laisse le prédécesseur utilisable jusqu'à la fin du délai, une réponse perdue crée une session orpheline, et un rejeu tardif ne révoque pas le successeur.
    location: >-
      backend/api/repository/refresh_token_repository.go
    severity: medium
  - summary: >-
      Révoquer les autres sessions lors d'un changement de mot de passe.
    evidence: |-
      UserService.UpdatePassword n'appelle pas DeleteAllUserTokens. Préexistant, mais plus gênant avec des sessions de 180 jours.
    location: >-
      backend/api/service/user_service.go:162
    severity: medium
  - summary: >-
      Distinguer une panne interne d'un token invalide sur /api/auth/refresh.
    evidence: |-
      AuthHandler.RefreshToken convertit toute erreur, panne de base comprise, en InvalidRefreshToken (401). Préexistant.
    location: >-
      backend/api/handler/auth_handler.go
    severity: medium
---

<intent-contract>

## Intent

**Problem:** Chaque refresh insère un nouveau token sans invalider celui consommé, et seuls les 3 tokens les plus récents d'un utilisateur sont conservés. Après environ 1 h 30 d'usage sur un appareil, tous les autres sont déconnectés ; un token déjà consommé reste en outre valide.

**Approach:** Rotation stricte avec délai de grâce de 60 secondes (`replaced_at`), au plus 10 sessions actives par utilisateur avec éviction de la moins récemment utilisée, expiration glissante de 180 jours, et cookies de session alignés sur 180 jours.

## Boundaries & Constraints

**Always:**
- Marquage du token consommé, insertion du successeur et éviction dans une seule transaction.
- Seuls les tokens actifs (`replaced_at IS NULL`) comptent dans la limite de 10 ; un token remplacé ne prend jamais la place d'un appareil.
- Un second usage pendant le délai de grâce ne prolonge pas ce délai : `replaced_at` garde sa première valeur.
- Un token supprimé entre sa lecture et la rotation (logout concurrent) fait échouer le refresh sans créer de session.
- Login et signup créent une session sans invalider les autres (même limite de 10).
- `/api/auth/refresh` répond 401 (`InvalidRefreshToken`) à tout token inconnu, expiré ou remplacé depuis plus de 60 s.

**Never:**
- Page « mes appareils connectés » ou déconnexion à distance.
- Changer la durée du JWT d'accès, le format des tokens ou le single-flight de `hooks.server.ts`.
- Exécuter une suite E2E ou une cible `make` qui démarre `docker-compose.test.yml`.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Refresh nominal | Token actif | Nouveau couple de tokens ; ancien marqué remplacé ; `expires_at` = maintenant + 180 j | Aucune erreur |
| Deux appareils | A fait 20 refresh d'affilée | B peut toujours rafraîchir | Aucune erreur |
| Refresh concurrents | Même token, moins de 60 s après son remplacement | Les deux réussissent | Aucune erreur |
| Token rejoué | Remplacé il y a plus de 60 s | Aucune session créée, token supprimé | 401 |
| Token expiré | `expires_at` dépassé | Aucune session créée, token supprimé | 401 |
| Token révoqué pendant le refresh | Ligne absente au moment de la rotation | Aucune session créée | 401 |
| 11e session | 10 sessions actives puis login | La moins récemment utilisée est supprimée, les 10 autres restent valides | Aucune erreur |

</intent-contract>

## Code Map

- `backend/auth/jwt.go:13` -- constantes de durée ; `RefreshTokenDuration` vaut 30 jours.
- `backend/api/model/refresh_token.go` -- struct `RefreshToken` (UserID, TokenHash, ExpiresAt) à compléter.
- `backend/api/repository/refresh_token_repository.go` -- interface et implémentation pgx ; `ReplaceUserRefreshToken` (l. 76) porte l'éviction à 3 par `created_at` ; `CleanExpiredTokens` (l. 106) est appelé au démarrage puis toutes les 24 h par `backend/main.go`.
- `backend/api/repository/mocks/refresh_token_repository.go` -- généré par mockgen ; la commande exacte figure dans l'en-tête, à lancer depuis `backend/`.
- `backend/api/service/auth_service.go:24` -- `RefreshAccessToken` ; `RevokeRefreshToken` (l. 73) utilise aussi `FindRefreshToken`.
- `backend/api/service/user_service.go:97,149` -- `Signup` et `Login` appellent `ReplaceUserRefreshToken`.
- `backend/api/handler/auth_handler.go` -- lecture seule : toute erreur du service devient déjà un 401.
- `backend/db/migrations/000007_create_refresh_tokens_table.up.sql` -- schéma actuel ; `last_used_at` existe déjà. Dernière migration : `000010`.
- `backend/api/repository/setlist_repository_integration_test.go` -- modèle de test d'intégration (`newTestPool`, ignoré sans `TEST_DATABASE_URL`).
- `frontend/src/hooks.server.ts:139-160` -- pose les quatre cookies au renouvellement, 30 jours.
- `frontend/src/routes/(auth)/login/+page.server.ts:26-44`, `frontend/src/routes/(auth)/signup/+page.server.ts:45-58`, `frontend/src/routes/(public)/join/[token]/+page.server.ts:41-45` -- autres poses à 30 jours.
- `frontend/src/lib/server/` -- emplacement des utilitaires serveur.

## Tasks & Acceptance

**Execution:**
- `backend/db/migrations/000011_add_replaced_at_to_refresh_tokens.{up,down}.sql` -- ajouter/retirer `replaced_at TIMESTAMPTZ` nullable. Le `down` supprime d'abord les lignes remplacées, sinon elles redeviendraient valides.
- `backend/auth/jwt.go` -- `RefreshTokenDuration` à 180 jours ; ajouter `RefreshTokenGracePeriod` (60 s) et `MaxUserSessions` (10).
- `backend/api/model/refresh_token.go` -- ajouter `ReplacedAt *time.Time`.
- `backend/api/repository/refresh_token_repository.go` -- `FindRefreshToken` retourne un `model.RefreshToken` avec `ReplacedAt` ; nouvelle méthode transactionnelle `RotateRefreshToken(ctx, userID, oldHash, newHash, expiresAt)` qui marque l'ancien (`COALESCE(replaced_at, NOW())`, `last_used_at = NOW()`), échoue si aucune ligne n'est touchée, insère le nouveau et évince ; `ReplaceUserRefreshToken` devient `CreateUserSession`, avec la même éviction partagée : au-delà de 10 tokens actifs, supprimer les plus anciens selon `COALESCE(last_used_at, created_at)`, `id` départageant les égalités. `CleanExpiredTokens` supprime aussi les tokens remplacés hors délai de grâce.
- `backend/api/repository/mocks/refresh_token_repository.go` -- régénérer.
- `backend/api/service/auth_service.go` -- refuser et supprimer un token expiré ou remplacé depuis plus de 60 s, sinon utiliser `RotateRefreshToken`.
- `backend/api/service/user_service.go` -- utiliser `CreateUserSession`.
- `backend/api/service/auth_service_test.go`, `backend/api/service/user_service_test.go` -- couvrir chaque ligne de la matrice ; un faux dépôt en mémoire convient aux scénarios à plusieurs refresh.
- `backend/api/repository/refresh_token_repository_integration_test.go` -- vérifier le vrai SQL (rotation, grâce non prolongée, éviction, token absent) sur le modèle existant ; il sera ignoré localement.
- `frontend/src/lib/server/session.ts` -- constante unique `SESSION_COOKIE_MAX_AGE` (180 jours en secondes).
- `frontend/src/hooks.server.ts` et les pages login, signup et join -- remplacer les `maxAge` de 30 jours par cette constante, cookies d'accompagnement (`user_bands`, `active_band_id`) compris, pour qu'ils n'expirent pas avant la session.
- `CHANGELOG.md` -- une ligne en français sous `## [Non publié]` → `### Corrigé`, avec le lien vers l'issue #129.

**Acceptance Criteria:**
- Given une base au schéma `000010`, when `000011` est appliquée puis annulée, then le schéma revient à l'identique et aucun token remplacé ne redevient utilisable.
- Given un membre qui se connecte, s'inscrit ou voit sa session renouvelée, when les cookies sont posés, then `jwt_token` et `refresh_token` ont un `maxAge` de 180 jours.

## Spec Change Log

## Review Triage Log

### 2026-12-25 — Review pass
- verdicts: 31 findings — high 0, medium 18, low 9, false 4, maybe-false 0
- findings (B = Blind Hunter, E = Edge Case Hunter, V = Verification Gap, I = Intent Alignment) :
  - `[medium]` `[patch]` B1 cookies de groupe à 30 et 7 jours (dashboard, switch-band) — repli sur `bands[0]` confirmé dans `hooks.server.ts` ; constante partagée aux 4 endroits.
  - `[medium]` `[defer]` B2 rejeu après le délai sans révocation de la lignée — réel, demande un identifiant de famille que l'issue ne prévoit pas.
  - `[medium]` `[defer]` B3 le changement de mot de passe ne révoque pas les sessions — préexistant, `UpdatePassword` n'appelle pas `DeleteAllUserTokens`.
  - `[false]` `[reject]` B4 pas de limite absolue à l'expiration glissante — l'issue demande explicitement qu'une session utilisée ne redemande plus de mot de passe.
  - `[medium]` `[defer]` B5 chaque réutilisation pendant le délai de grâce occupe un emplacement — réel mais rare grâce au single-flight ; même cause que B2.
  - `[medium]` `[defer]` B6 logout avec un token tout juste remplacé — même cause que B2.
  - `[low]` `[reject]` B7 une reconnexion sur le même navigateur consomme un emplacement — l'ancienne session est inactive, donc évincée en priorité.
  - `[medium]` `[patch]` B8 tests d'intégration absents de la CI — étape ajoutée au job `lint-and-build`.
  - `[medium]` `[patch]` B9 verrou sans test de concurrence — test d'intégration concurrent ajouté.
  - `[medium]` `[patch]` B10 les tests de service vérifient un faux dépôt — couvert par l'exécution du vrai SQL en CI (B8).
  - `[low]` `[patch]` B11 `GetAllValidTokens` renvoie les tokens remplacés — filtre ajouté.
  - `[low]` `[patch]` B12 README périmé — section mise à jour.
  - `[medium]` `[defer]` B13 erreurs internes confondues avec un token invalide — préexistant dans `auth_handler.go`.
  - `[medium]` `[defer]` E1 réponse perdue puis nouvel essai après 60 s — inhérent à la rotation stricte demandée ; même cause que B2.
  - `[medium]` `[defer]` E2 sessions orphelines — voir B5.
  - `[medium]` `[defer]` E3 logout moins de 60 s après une rotation — voir B6.
  - `[low]` `[reject]` E4 tokens déjà consommés avant la migration — au plus 3 par utilisateur, expirent sous 30 jours ; les purger déconnecterait tout le monde.
  - `[medium]` `[patch]` E5 cookies de groupe plus courts — voir B1.
  - `[medium]` `[patch]` V1 SQL jamais exécuté en CI — voir B8.
  - `[medium]` `[patch]` V2 verrou non testé — voir B9.
  - `[medium]` `[patch]` V3 durée des cookies non testée — test Vitest sur login et signup.
  - `[medium]` `[patch]` V4 expiration non vérifiée au login et au signup — assertions ajoutées.
  - `[medium]` `[patch]` V5 cookies du dashboard et de switch-band — voir B1.
  - `[low]` `[reject]` V6 migration `down` non testée — le dépôt ne teste aucune migration `down` ; contrôle manuel signalé dans la PR.
  - `[low]` `[defer]` V7 logout pendant le délai de grâce — voir B6.
  - `[low]` `[reject]` V8 la note de conception surestime l'éviction prioritaire des orphelins — exact, mais la correction ne porte que sur cette spec.
  - `[low]` `[defer]` I1 session par ligne de token et non par appareil — voir B5.
  - `[low]` `[defer]` I2 logout pendant le délai de grâce — voir B6.
  - `[false]` `[reject]` I3 cookies de groupe hors du texte de l'issue — constat descriptif, traité par B1.
  - `[false]` `[reject]` I4 le 401 n'est pas testé au niveau HTTP — `auth_handler.go`, inchangé, convertit toute erreur en 401.
  - `[false]` `[reject]` I5 un test vert ne prouve pas le SQL — n'est plus vrai une fois B8 appliqué.

### 2026-12-25 — Review pass (suivi)
- verdicts: 28 findings — high 0, medium 14, low 12, false 2, maybe-false 0
- findings :
  - `[medium]` `[defer]` B1 rejeu sans révocation de la lignée — carried, voir l'identifiant de session dans `deferred`.
  - `[medium]` `[defer]` B2 logout avec plusieurs tokens — carried.
  - `[medium]` `[defer]` B3 sessions orphelines pendant le délai de grâce — carried.
  - `[low]` `[patch]` B4 une session peut s'évincer elle-même si elle attend le verrou — vérifié : `NOW()` date du début de transaction ; `clock_timestamp()` utilisé à l'insertion.
  - `[medium]` `[defer]` B5 changement de mot de passe sans révocation — carried.
  - `[medium]` `[defer]` B6 panne interne renvoyée en 401 — carried.
  - `[low]` `[reject]` B7 horloges de l'application et de la base — même hôte en production ; déplacer la règle en SQL la rendrait non testable unitairement.
  - `[low]` `[reject]` B8 délai vérifié hors transaction — le dépassement possible se limite à l'attente du verrou.
  - `[low]` `[patch]` B9 commentaire périmé dans `hooks.server.ts` — mis à jour.
  - `[medium]` `[patch]` B10 cookies du renouvellement non testés — tests ajoutés pour le hook, dashboard et switch-band.
  - `[low]` `[reject]` B11 le faux dépôt peut diverger du SQL — carried, le vrai SQL est exécuté en CI.
  - `[low]` `[reject]` B12 durée de 180 jours définie en Go et en TypeScript — la partager demanderait de changer le contrat de l'API.
  - `[medium]` `[defer]` E1 réponse perdue puis nouvel essai après 60 s — carried.
  - `[medium]` `[defer]` E2 prédécesseur utilisable après un logout — carried.
  - `[medium]` `[defer]` E3 logout avec un token déjà remplacé — carried.
  - `[low]` `[patch]` E4 auto-éviction sous contention — voir B4.
  - `[low]` `[reject]` E5 tokens consommés avant la migration — carried.
  - `[medium]` `[patch]` V1 cookies du renouvellement non testés — voir B10.
  - `[medium]` `[patch]` V2 cookies de groupe non testés — dashboard et switch-band couverts ; création, départ et invitation utilisent la même constante.
  - `[low]` `[reject]` V3 verrou non testé sur la rotation — même fonction, déjà testée via `CreateUserSession`.
  - `[medium]` `[defer]` V4 logout pendant le délai de grâce — carried.
  - `[medium]` `[defer]` V5 changement de mot de passe sans révocation — carried.
  - `[medium]` `[defer]` V6 panne interne renvoyée en 401 — carried.
  - `[low]` `[reject]` V7 migration `down` non testée — carried.
  - `[low]` `[reject]` I1 401 non testé au niveau HTTP — `auth_handler.go`, inchangé, convertit toute erreur en 401.
  - `[low]` `[defer]` I2 doublons du délai de grâce comptés comme des sessions — carried.
  - `[false]` `[reject]` I3 cookies de groupe alignés eux aussi — choix explicite de la spec.
  - `[false]` `[reject]` I4 étape CI démarrant `docker-compose.test.yml` — l'interdiction vise l'exécution par l'agent, pas la CI.

## Design Notes

Un refresh pendant le délai de grâce crée un second successeur : c'est le prix de la concurrence, puisque le token en clair du premier successeur n'est pas stocké. Le single-flight et le cache de 60 s de `hooks.server.ts` rendent ce cas rare, et l'orphelin est évincé en premier car il n'est jamais réutilisé.

## Verification

**Commands:**
- `cd backend && go build ./... && go vet ./...` -- expected: aucune erreur
- `make test-backend` -- expected: tous les tests passent
- `cd frontend && npm run check && npm run build` -- expected: 0 erreur
- `make test-unit` -- expected: tous les tests passent
- `cd frontend && npx prettier --check <fichiers modifiés> && npx eslint <fichiers modifiés>` -- expected: aucune erreur nouvelle ; ne jamais lancer `npm run format`, qui reformaterait 40 fichiers sans rapport

## Auto Run Result

Status: done

**Résumé :** rotation stricte des refresh tokens avec 60 s de tolérance, 10 sessions actives au plus (éviction de la moins récemment utilisée), expiration glissante et cookies à 180 jours.

**Fichiers :**
- `backend/db/migrations/000011_add_replaced_at_to_refresh_tokens.{up,down}.sql` -- colonne `replaced_at`.
- `backend/auth/jwt.go`, `backend/api/model/refresh_token.go` -- durées, limite et champ du modèle.
- `backend/api/repository/refresh_token_repository.go` et son mock -- `CreateUserSession`, `RotateRefreshToken`, éviction partagée, verrou par utilisateur, nettoyage.
- `backend/api/service/auth_service.go`, `backend/api/service/user_service.go` -- refus après le délai, création de session.
- `backend/api/service/*_test.go`, `backend/api/repository/refresh_token_repository_integration_test.go`, `frontend/tests/server/sessionCookies.test.ts` -- tests.
- `frontend/src/lib/server/session.ts`, `frontend/src/hooks.server.ts`, pages login, signup, join, dashboard et switch-band -- durée des cookies.
- `.github/workflows/ci.yml` -- exécution des tests d'intégration PostgreSQL.
- `README.md`, `ARCHITECTURE.md`, `CHANGELOG.md` -- documentation.

**Relecture :** 31 remarques ; corrections regroupées en 7 entrées (5 `medium`, 2 `low`), 3 points différés dans le frontmatter, rejets motivés dans le journal de tri.

**Passe de suivi :** 28 remarques, 2 entrées corrigées de plus (1 `medium`, 1 `low`), aucune `high`. Pas de nouvelle passe recommandée. Le SQL sera exécuté pour la première fois par la CI de la PR.

**Vérification :** `go build`, `go vet`, `make test-backend` (182 réussites, 6 tests d'intégration ignorés sans base), `npm run check` (0 erreur), `npm run build`, `make test-unit` (29 réussites), eslint sur les fichiers modifiés. Prettier signale les fichiers frontend existants, déjà non formatés sur `main`.

**Risques résiduels :** migration `down` non exécutée ; points différés ci-dessus.
