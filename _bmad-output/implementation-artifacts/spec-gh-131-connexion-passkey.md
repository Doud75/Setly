---
title: 'Connexion par passkey (Face ID, Touch ID, empreinte)'
type: 'feature'
created: '2026-12-26'
status: 'done'
baseline_revision: 'e632a36209efbcdffc875c2c7e304354f1b4041f'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md']
warnings: ['Branche partie de celle de #152, qui contient #144 et #147 : à fusionner après elles.']
deferred: []
---

<intent-contract>

## Issue (texte d'origine)

## User story

En tant que musicien, je veux me connecter avec **Face ID, Touch ID ou mon empreinte** (passkey), afin de ne plus jamais avoir à taper ni retenir de mot de passe, y compris dans la PWA installée.

Les passkeys sont synchronisées par iCloud Keychain et le gestionnaire de mots de passe Google : un membre qui change de téléphone retrouve sa passkey. Ça répond directement au problème des mots de passe perdus, sans service tiers ni email.

## Tâches

### Base de données

1. Migration : table `user_passkeys` (`id`, `user_id` FK `users` `ON DELETE CASCADE`, `credential_id` unique, `public_key`, `sign_count`, `transports`, `aaguid`, `name` modifiable (ex. « iPhone de Léa »), `created_at`, `last_used_at`).

### Backend

2. Bibliothèque `github.com/go-webauthn/webauthn`. Configuration via `backend/config/` : `WEBAUTHN_RP_ID` (ex. `setly.fr`, `localhost` en dev), `WEBAUTHN_RP_ORIGINS`, `WEBAUTHN_RP_NAME` (« Setly »), à ajouter à `.env.example`.
3. **Enregistrement** (`JWTAuthUserOnly`) : `POST /api/user/passkeys/register/begin` et `/finish`. Les données de session WebAuthn (challenge) sont stockées dans Redis avec un TTL de 5 min et consommées une seule fois. User verification `required`, resident key `required` (pour permettre la connexion sans saisir de nom d'utilisateur).
4. **Connexion** (public, rate-limité) : `POST /api/auth/passkey/begin` et `/finish`, en mode « discoverable » (aucun nom d'utilisateur demandé). Au succès : mise à jour de `sign_count` et `last_used_at`, puis **exactement la même** `AuthResponse` que `UserService.Login`.
5. **Gestion** (`JWTAuthUserOnly`) : `GET /api/user/passkeys`, `PATCH /api/user/passkeys/{id}` (renommer), `DELETE /api/user/passkeys/{id}`. Refuser la suppression si c'est le dernier moyen de connexion du compte (pas de mot de passe, pas d'identité Google, une seule passkey).

### Frontend

6. Le serveur SvelteKit relaie les appels au backend et pose les cookies au succès, comme pour le login classique (le navigateur n'appelle jamais le backend directement). Côté navigateur, `navigator.credentials.create/get`, ou `@simplewebauthn/browser` pour l'encodage.
7. Page de connexion : bouton « Se connecter avec une passkey », et `autocomplete="username webauthn"` sur le champ nom d'utilisateur pour l'interface conditionnelle (suggestion automatique de la passkey).
8. Paramètres du compte, section « Connexion » : liste des passkeys (nom, date, dernière utilisation), ajouter, renommer, supprimer.
9. Après une connexion par mot de passe réussie sur un appareil compatible (`PublicKeyCredential.isUserVerifyingPlatformAuthenticatorAvailable()`), proposer une fois « Activer Face ID / empreinte pour la prochaine fois ? » (refus mémorisé par appareil).

## Critères d'acceptation

- [ ] Étant donné un membre connecté, quand il ajoute une passkey, alors elle apparaît dans ses paramètres et il peut se reconnecter avec, sans saisir de nom d'utilisateur.
- [ ] Étant donné un challenge déjà consommé ou expiré, alors l'enregistrement ou la connexion échoue.
- [ ] Étant donné une assertion dont l'origine ne fait pas partie de `WEBAUTHN_RP_ORIGINS`, alors la connexion échoue.
- [ ] Les sessions issues d'une passkey sont identiques aux sessions classiques.
- [ ] La suppression du dernier moyen de connexion d'un compte est refusée.
- [ ] Le navigateur sans support WebAuthn n'affiche aucun bouton passkey, et le login classique fonctionne.
- [ ] Tests unitaires des services (challenge à usage unique, règles de suppression, sessions), mocks à jour.
- [ ] `CHANGELOG.md` : une ligne sous `## [Non publié]` → `### Ajouté`.

## Remarques

- Ce ticket et #95 (Google) touchent tous les deux la page de connexion et les paramètres du compte : la section « Connexion » des paramètres doit accueillir les deux.
- WebAuthn exige HTTPS (ou `localhost`). Vérifier la PWA installée sur iOS et Android avant la release.


## Intent

**Problem:** Les membres oublient leur mot de passe et doivent le taper sur chaque appareil.

**Approach:** Ajouter des passkeys comme moyen de connexion facultatif, à côté du mot de passe et de Google, avec `go-webauthn/webauthn` et les conventions déjà en place pour Google (#95).

## Boundaries & Constraints

**Always:**
- Tout ce que l'issue demande, sauf précision ci-dessous. En cas d'écart entre l'issue et le code actuel (routes, `newApp`, `/api/features`, politique de session), suivre le code actuel.
- **Fonction facultative :** sans configuration `WEBAUTHN_*` complète et valide, aucune route ni aucun bouton, et le reste de l'application marche. Une configuration partielle est journalisée. Prévoir les fichiers Compose et la documentation, comme pour Google.
- **Ajouter une passkey** demande le mot de passe actuel, avec `confirmPassword` et son compteur partagé, vérifié avant de créer le challenge. Un compte sans mot de passe suit la même règle que pour l'email de récupération (#147).
- **Challenges :** générés par le serveur, dans Redis, 5 minutes, consommés de façon atomique avant toute vérification, liés à l'usage (ajout ou connexion) et, pour l'ajout, au compte. Pour la connexion, liés aussi au navigateur par un cookie `HttpOnly`, comme le flux Google.
- **Vérifications :** origine, RP ID, présence et vérification de l'utilisateur obligatoires, `credential_id` unique entre tous les comptes, et user handle égal à celui du compte propriétaire. Conserver les indicateurs de sauvegarde (BE/BS) dont la bibliothèque a besoin ; les passkeys synchronisées gardent un compteur à 0. Un compteur qui recule refuse la connexion et laisse une trace sans donnée sensible.
- **User handle :** aléatoire et stable par compte, sans donnée personnelle.
- **Erreurs de connexion publiques :** un seul message, qui ne révèle ni l'existence d'un compte ni celle d'une passkey. Routes publiques limitées par IP comme la connexion.
- **Session :** même chemin de création que `UserService.Login`, cookies posés par le serveur SvelteKit.
- **Dernier moyen de connexion :** la règle tient compte du mot de passe, de Google et des passkeys, aussi pour délier Google. Elle reste vraie avec deux suppressions simultanées (verrou sur le compte, comme l'existant).
- Routes de gestion : `DenyPAT`, session actuelle exigée, et accès limité aux passkeys du compte (404 sinon). Au plus 10 passkeys par compte. Nom nettoyé, limité et affiché sans HTML.
- **Changement de mot de passe :** les passkeys restent. La page « Mon Compte » le dit près du formulaire quand il y en a, avec un lien vers la liste, comme pour l'email.
- Suppression d'une passkey : mot de passe demandé si le compte en a un, comme pour délier Google.
- Proposition après connexion par mot de passe : discrète, une fois par appareil, jamais bloquante, et cohérente avec la proposition d'email existante (pas deux propositions à la fois).
- Navigateur sans WebAuthn : aucun bouton passkey, et la connexion classique marche. Annuler la fenêtre du système n'affiche pas une erreur alarmante.
- Interface conditionnelle (suggestion automatique) sans gêner le bouton explicite : une seule demande WebAuthn à la fois.
- Interface en français, accessible au clavier, cohérente en clair et en sombre.
- Migration `000018`, avec `down`. Verrouiller la version des dépendances ; seules `github.com/go-webauthn/webauthn` et `@simplewebauthn/browser` sont autorisées.

**Never:**
- Lancer Docker, une suite E2E ou `npm run format`.
- Journaliser challenge, réponse WebAuthn, cookie ou `credential_id`.
- Faire confiance à une valeur du navigateur pour l'origine ou le RP ID.
- Créer un compte avec une passkey, ou traiter #148 et #154.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior |
|----------|--------------|---------------------------|
| Ajout | Mot de passe correct, réponse valide | Passkey listée, connexion possible sans nom d'utilisateur |
| Ajout, mauvais mot de passe | — | 401, compteur partagé, aucun challenge |
| Ajout terminé par un autre compte | Challenge d'un autre compte | Refusé, rien d'enregistré |
| Passkey déjà connue | `credential_id` existant | Refusé avec un message clair, sans révéler un autre compte |
| Challenge rejoué, expiré ou d'un autre usage | — | Refusé |
| Autre navigateur | Cookie absent ou différent | Connexion refusée |
| Origine ou RP ID étrangers | — | Refusé |
| Utilisateur non vérifié | UV absent | Refusé |
| Passkey supprimée côté Setly | Connexion | Message générique |
| Dernier moyen de connexion | Suppression ou délier Google | 409, rien ne change |
| Redis indisponible | Ajout ou connexion | 503, la connexion par mot de passe marche |

</intent-contract>

## Code Map

- `backend/api/service/identity_service.go`, `backend/auth/oauth/`, handlers et routes serveur SvelteKit de Google -- modèle : état à usage unique, cookie, activation, liaison, dernier moyen de connexion.
- `backend/api/service/password_confirmation.go`, `backend/api/service/email_service.go` -- confirmation du mot de passe et comptes sans mot de passe.
- `backend/main.go` (`newApp`, `repositories`, routes), `backend/main_test.go` -- câblage, tableau des politiques de routes.
- `backend/config/`, `.env.example`, fichiers `docker-compose*`, `README.md`, `ARCHITECTURE.md`, `backend/README.md`, `backend/postman/` -- configuration et documentation (nombre de routes compris).
- `frontend/src/lib/components/account/`, page « Mon Compte », page de connexion, `EmailPrompt.svelte`, `frontend/src/lib/server/` -- interface.
- `frontend/src/service-worker*` ou configuration PWA -- ne pas mettre ces données en cache, comme pour `/api/user/email`.

## Tasks & Acceptance

**Execution:**
- Migration, dépôt et mocks, service, handlers, configuration, routes, interface, documentation, `CHANGELOG.md`.
- Tests Go avec un authentificateur logiciel qui signe de vraies réponses : chaque ligne de la matrice doit traverser la bibliothèque, sans la simuler. Tests d'intégration SQL (concurrence comprise) dans le style existant.
- Tests Vitest des composants et des routes serveur. Scénario Playwright avec l'authentificateur virtuel de Chromium (CDP), écrit mais non lancé, et configuration de l'environnement de test si nécessaire.

**Acceptance Criteria:** celles de l'issue, plus la matrice ci-dessus.

## Spec Change Log

## Review Triage Log

Relecture de sécurité du 2026-12-26, par l'agent principal (le code venait d'un autre agent) :

- Corrigé : ouvrir la page de connexion consommait la limite par IP partagée avec le mot de passe. `/api/auth/passkey/begin` a maintenant sa propre fenêtre (`LimitRequests`).
- Corrigé : le message de suppression précise que les appareils déjà connectés le restent.
- Reporté à #154 : un compte sans mot de passe ajoute une passkey avec sa seule session, comme pour l'email de récupération.
- Vérifié sans problème : challenge, origine, domaine, UV, user handle, compteur, dernier moyen de connexion, requêtes intersites, cadres tiers, journaux, cache du service worker.

## Verification

- `cd backend && go build ./... && go vet ./... && go test ./...` -- expected: aucune erreur
- `make test-unit`, `cd frontend && npm run check && npm run build`, ESLint sur les fichiers modifiés -- expected: aucune erreur

## Auto Run Result

Statut : `done`. Tests Go, 450 tests Vitest, svelte-check et ESLint passent après intégration de `main`. SQL, migration et Playwright laissés à la CI. Aucun appareil réel testé.
