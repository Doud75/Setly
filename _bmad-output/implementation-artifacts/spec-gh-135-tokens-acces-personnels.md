---
title: "Tokens d'accès personnels (PAT) pour l'API"
type: 'feature'
created: '2026-12-25'
status: 'done'
baseline_revision: '5e8ddd09151d67483e3b9a7226e61c1cad564ded'
review_loop_iteration: 0
followup_review_recommended: true
context: ['{project-root}/CLAUDE.md', '{project-root}/ARCHITECTURE.md']
warnings: []
deferred:
  - "Pas de nombre maximal de tokens par compte"
  - "Débit par token sans doute serré pour une IA"
  - "Tokens révoqués ou expirés jamais purgés"
---

<intent-contract>

## Intent

**Problem:** Un client externe (IA personnelle, script) n'a aucun moyen propre de s'authentifier auprès de l'API : seuls les JWT de session, posés en cookies httpOnly, sont acceptés.

**Approach:** Des tokens d'accès personnels créés et révoqués depuis « Mon Compte », limités par des scopes, acceptés par le backend en `Authorization: Bearer setly_…` à côté du JWT.

## Boundaries & Constraints

**Always:**
- Token : `setly_` + 32 octets de `crypto/rand` en base64url sans padding. Seul son SHA-256 est en base. Le clair n'apparaît que dans la réponse de création : jamais dans un log, une liste ou une erreur.
- Scopes : `songs:read`, `songs:write`, `setlists:read`, `setlists:write`, `bands:read`, `interludes:read`, `interludes:write`. Un scope d'écriture implique la lecture du même domaine, et d'elle seule.
- Chaque route protégée déclare le scope exigé d'un PAT, ou qu'elle les refuse tous. Le défaut est le refus : une route ajoutée sans déclaration n'est pas ouverte aux PAT.
- Un token inconnu, expiré ou révoqué reçoit 401 sur toutes les routes protégées, y compris celles fermées aux PAT. Un token valide sans le scope, ou sur une route fermée aux PAT, reçoit 403 avec un code `apierror` propre à ce cas.
- Pour les routes de groupe, `X-Band-ID` et l'appartenance au groupe sont vérifiés à chaque requête, comme avec un JWT ; `AdminOnly` s'applique aussi aux PAT.
- La validité est relue en base à chaque requête, sans cache : la révocation est immédiate.
- Une erreur de base pendant la vérification donne 500, pas 401.
- Le comportement des requêtes avec JWT ne change pas.
- Migration numérotée `000012` : `000011` est prise par la PR de #129, pas encore fusionnée.

**Never:**
- Ajouter une dépendance, exposer publiquement l'API, écrire un serveur MCP ou de l'OAuth : ce sont les tickets suivants.
- Lancer `npm run format`, Docker ou une suite E2E.
- Un PAT ne peut ni créer, ni lister, ni révoquer des tokens, ni changer le mot de passe.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Création | `POST /api/user/api-tokens` avec `{name, scopes, expires_in_days}`, JWT | 201 avec les métadonnées et `token` en clair | Aucune erreur |
| Création invalide | Nom vide ou de plus de 100 caractères, aucun scope, scope inconnu, durée hors de 1 à 365 | Rien n'est créé | 400 `VALIDATION_FAILED` |
| Sans expiration | `expires_in_days` absent ou null | `expires_at` null | Aucune erreur |
| Liste | `GET /api/user/api-tokens`, JWT | Tokens non révoqués du compte, expirés compris, du plus récent au plus ancien, sans secret ni hash ; `[]` si aucun | Aucune erreur |
| Révocation | `DELETE /api/user/api-tokens/{id}`, JWT | 204, l'appel suivant avec ce token reçoit 401 | Token d'un autre compte, inconnu ou déjà révoqué : 404 |
| Lecture | PAT `songs:read` ou `songs:write`, `GET /api/song`, groupe du propriétaire | 200 | Aucune erreur |
| Autre groupe | Même PAT, groupe d'un tiers | Aucune donnée | 403 `FORBIDDEN` |
| Scope manquant | PAT `songs:read`, `POST /api/song` | Aucun effet | 403, code propre au scope |
| Token invalide | PAT inconnu, expiré ou révoqué | Aucun effet | 401 |
| Gestion par PAT | PAT valide, `/api/user/api-tokens` ou `PUT /api/user/password` | Aucun effet | 403 |
| Débit dépassé | Plus de requêtes que la limite avec un même PAT | Les autres tokens et les sessions JWT ne sont pas touchés | 429 avec `Retry-After` |
| Redis indisponible | PAT valide | Requête servie (fail-open, comme aujourd'hui) | Aucune erreur |

</intent-contract>

## Code Map

- `backend/main.go:60-115` -- câblage des middlewares et de toutes les routes.
- `backend/api/middleware/auth.go` -- `JWTAuth` (groupe) et `JWTAuthUserOnly` ; `validateJWT` lit le Bearer. Point d'entrée des PAT.
- `backend/api/middleware/admin.go` -- `AdminOnly`, lit utilisateur et groupe dans le contexte ; inchangé.
- `backend/api/middleware/ratelimit.go` -- `RateLimiter` par IP : fenêtre `rateWindow`/`rateMaxInWindow`, `writeTooMany`, fail-open. La partie blocage sur 401 concerne la connexion, pas les PAT.
- `backend/api/middleware/auth_test.go`, `ratelimit_test.go` -- modèles de tests (miniredis disponible).
- `backend/api/repository/refresh_token_repository.go` et `mocks/` -- modèle de repository ; mocks générés par `mockgen` (commande en tête de chaque mock).
- `backend/api/repository/setlist_repository_integration_test.go` -- modèle de test sur vraie base, ignoré sans base.
- `backend/api/apierror/` -- codes et constructeurs d'erreurs.
- `backend/api/handler/user_handler.go`, `helpers.go` -- modèle de handler et de traduction d'erreurs (`mapUserError`).
- `backend/api/service/validation.go`, `errors.go` -- `ValidationError` et erreurs sentinelles.
- `backend/db/migrations/000009_create_band_invitations.*.sql` -- modèle de migration.
- `frontend/src/routes/(app)/settings/account/` -- page « Mon Compte » : une action `default` pour le mot de passe, à renommer car SvelteKit interdit `default` à côté d'actions nommées.
- `frontend/src/lib/stores/modalStore.ts`, `frontend/src/lib/components/ui/` -- modale et composants existants à réutiliser.
- `frontend/tests/settings/account.spec.ts` -- specs Playwright existantes de la page, qui doivent continuer de passer.
- `ARCHITECTURE.md:80-95` -- description des middlewares.

## Tasks & Acceptance

**Execution:**
- `backend/db/migrations/000012_create_api_tokens.{up,down}.sql` -- table `api_tokens` : `id`, `user_id` (FK `users`, `ON DELETE CASCADE`, indexée), `name`, `token_hash` unique, `prefix`, `scopes`, `expires_at` null, `last_used_at` null, `revoked_at` null, `created_at`. Dates avec fuseau, comme les tables récentes.
- `backend/api/model/`, `repository/` (+ mock généré), `service/`, `handler/` -- création, liste, révocation, authentification d'un token. `prefix` : `setly_` et les 6 premiers caractères du secret.
- `backend/api/middleware/` -- authentification JWT ou PAT, contrôle du scope, débit par token avec la fenêtre existante, clé fondée sur l'identifiant du token.
- `last_used_at` -- mis à jour au plus une fois par minute et par token ; un échec est journalisé sans faire échouer la requête.
- `backend/main.go` -- scope de chaque route : lectures et écritures de morceaux, setlists et interludes selon leur domaine ; `bands:read` pour `GET /api/user/info`, `GET /api/user/bands` et `GET /api/bands/{bandId}/members` ; toutes les autres routes protégées refusent les PAT.
- Tests Go -- service (génération, validation, scopes, expiration, révocation), middleware (chaque ligne de la matrice qui le concerne, groupe d'un tiers, route sans déclaration, JWT inchangé), handler, et repository en test d'intégration.
- `frontend/src/routes/(app)/settings/account/` -- section « Accès API » : liste (nom, préfixe, scopes, création, expiration, dernier usage), création avec cases à cocher et durée (30 jours, 90 jours par défaut, 1 an, sans expiration), affichage unique du token avec bouton copier et avertissement, révocation avec confirmation. Un échec de chargement de la liste ne bloque pas le changement de mot de passe.
- `frontend/tests/settings/account.spec.ts` -- scénario créer, voir une seule fois, révoquer. Écrit mais non lancé.
- `ARCHITECTURE.md`, `CHANGELOG.md` (`### Ajouté`, lien vers #135) -- documentation en français.

**Acceptance Criteria:**
- Given un token créé, when la page est rechargée, then le token en clair n'est plus affiché nulle part et seul son préfixe est visible.
- Given un token révoqué dans l'interface, when il est présenté à l'API, then la réponse est 401 dès la requête suivante.

## Spec Change Log

- 2026-12-25, demande de l'utilisateur après la PR : changer de mot de passe révoque tous les tokens du compte, dans la même transaction (`PgUserRepository.UpdatePassword`). Remplace le report noté dans le journal de tri.

## Review Triage Log

### Passe 1 (2026-12-25) : aveugle, cas limites, trous de vérification, intention

Corrigé (patch) :
- medium : le test des routes ne voyait ni la perte d'`AdminOnly` ni un échange entre authentification de groupe et authentification simple.
- medium : un `PATAuth` construit sans limiteur désactivait le débit en silence.
- medium : durée choisie dans l'interface, échecs de chargement et de révocation non testés.
- medium : `setlists:read` donne accès au contenu des morceaux et interludes d'une setlist, sans que rien ne le dise.
- low : 429 sans code ni délai réel ; réponse de création sans `no-store` ; cause des erreurs 500 non journalisée ; panne du backend pendant une action ; annonces aux lecteurs d'écran ; fermeture tardive d'une autre modale ; documentation périmée ou trop affirmative.

Reporté (defer) :
- medium : changer de mot de passe ne révoque pas les tokens. Décision produit.
- low : pas de nombre maximal de tokens par compte ; la limite de débit se contourne en en créant plusieurs.
- low : débit de 5 requêtes par 12 s (valeurs existantes, comme demandé) sans doute serré pour une IA.
- low : tokens révoqués ou expirés jamais purgés de la base.
- low : pas de mode d'emploi pour l'utilisateur (URL, `X-Band-ID`) : à traiter avec l'exposition publique de l'API.

Sans action ici :
- high : la migration `000012` appliquée avant `000011` ferait ignorer `000011`. Réglé par l'ordre de fusion : #129 d'abord. Signalé dans la PR.
- medium : test d'intégration du repository ignoré en CI : l'étape qui le lance arrive avec la PR de #129.

Rejeté (reject) :
- low : tokens invalides non limités en débit : une lecture indexée par requête, comme un JWT valide aujourd'hui.
- low : `last_used_at` compte aussi les appels refusés : utile pour repérer un token qui insiste.
- low : redemander le mot de passe à la création : non demandé.
- low : caractères invisibles dans un nom que seul son auteur voit ; les interdire casserait des emojis.
- low : second token affiché à la place du premier : l'avertissement demande de copier avant.

### Passe 2 (2026-12-25) : relecture de suivi

Aucun défaut à corriger : ni trou d'authentification, ni SQL en défaut à la lecture.

## Design Notes

- Le blocage anti force brute n'est pas repris pour les PAT : 256 bits aléatoires ne se devinent pas, et bloquer une IP pénaliserait les autres membres.
- Le proxy SvelteKit remplace `Authorization` quand une session existe et le laisse passer sinon. Un PAT présenté à `/api/*` du site atteint donc déjà le backend ; ne rien changer au proxy.

## Verification

**Commands:**
- `cd backend && go build ./... && go vet ./...` -- expected: aucune erreur
- `make test-backend` -- expected: tous les tests passent
- `cd frontend && npm run check && npm run build` -- expected: 0 erreur
- `make test-unit` -- expected: tous les tests passent
- `cd frontend && npx eslint <fichiers modifiés>` -- expected: aucune erreur nouvelle

## Auto Run Result

**Statut :** done

Tokens d'accès personnels : table, authentification à côté du JWT, scopes déclarés route par route avec refus par défaut, débit par token, gestion depuis « Mon Compte ».

**Vérifications :** `go build`, `go vet`, `make test-backend`, `make test-unit` (35 tests), `npm run check` (0 erreur), `npm run build` et ESLint sur les fichiers touchés passent.

**Risques restants :** SQL et scénario Playwright jamais exécutés en local. La migration `000012` doit être déployée après `000011` (#129) ou avec elle.
