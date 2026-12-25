---
title: 'Connexion avec Google (SSO)'
type: 'feature'
created: '2026-12-25'
status: 'done'
baseline_revision: '1efcbc4cff5806f4c0feca83f4af33a95224f1fd'
review_loop_iteration: 0
followup_review_recommended: true
context: ['{project-root}/CLAUDE.md']
warnings: []
deferred: ['Confirmation Google avant de définir un premier mot de passe', 'Autres sessions conservées après déliaison (#144)', 'Migration down jamais exécutée', 'Limite de débit partagée par IP', 'Pas de limite de tentatives sur PUT /api/user/password', 'Autres redirectTo et from non vérifiés dans les pages chanson et interlude']
---

<intent-contract>

## Intent

**Problem:** Les membres oublient leur mot de passe et il n'existe aucun autre moyen de se connecter.

**Approach:** Une connexion Google (OpenID Connect) qui passe par le serveur SvelteKit : créer un compte sans mot de passe, se connecter, et lier ou délier Google depuis un compte existant.

## Boundaries & Constraints

**Always:**
- Une session issue de Google est identique à une session classique : même `AuthResponse`, mêmes cookies, mêmes durées, même groupe par défaut. Une seule fonction construit la session pour `Login`, `Signup` et Google.
- `state`, `nonce` et PKCE (S256) à chaque passage. Le `state` est stocké dans Redis (10 minutes) et consommé atomiquement à la première présentation, même si la suite échoue.
- Le `state` est lié au navigateur : SvelteKit le pose dans un cookie `httpOnly`, `sameSite=lax`, d'une heure (l'état côté serveur, lui, expire après 10 minutes) et le callback refuse tout `state` qui n'y correspond pas. Sans cela, un attaquant peut connecter une victime à son propre compte.
- L'`id_token` est vérifié entièrement : signature, `iss`, `aud`, expiration, `nonce`. L'identité est le `sub`, jamais l'email.
- Jamais de liaison automatique. Lier exige d'être connecté, au départ comme au retour, avec le même compte : le `state` garde le mode (connexion ou liaison) et l'identifiant du compte, et un `state` d'un mode est refusé dans l'autre.
- Le `signup_token` est aléatoire, à usage unique, valable 10 minutes, stocké haché dans Redis. Il reste dans un cookie `httpOnly`, jamais dans une URL ni dans le HTML. Un nom d'utilisateur refusé (déjà pris, invalide) ne le consomme pas.
- Configuration : `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REDIRECT_URL`. S'il en manque une, la fonctionnalité est désactivée : routes en 404, boutons masqués, aucun appel à Google au démarrage. Une panne de Google ne doit jamais empêcher le backend de démarrer.
- Le secret, les codes, les `state` et les tokens ne sont jamais journalisés ni envoyés au navigateur. L'email n'est jamais journalisé ; il n'est montré qu'au titulaire du compte, dans ses paramètres.
- L'email Google est conservé à titre informatif (colonne nullable, scope `email`), jamais utilisé pour reconnaître un compte.
- Un compte qui a un mot de passe doit le saisir pour lier ou délier Google : une session volée ne suffit pas à ajouter ou retirer un moyen de connexion.
- Nouvelles routes : politique des tokens d'accès personnels `DenyPAT` pour celles qui exigent une connexion, limite de débit identique à celle du login pour les routes publiques, et table des politiques de `main_test.go` complétée.
- Migration numérotée `000014` : `000013` est prise par la PR de #90, à fusionner avant celle-ci.

**Never:**
- Appeler Google dans un test ; lancer Docker ou une suite E2E ; lancer `npm run format`.
- Utiliser une autre dépendance que `golang.org/x/oauth2` et `github.com/coreos/go-oidc/v3`.
- Ajouter un autre fournisseur, ou une réinitialisation par email.
- Modifier la durée ou la rotation des sessions.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Première connexion | Identité Google inconnue | Page « Choisis ton nom d'utilisateur » pré-remplie depuis le nom Google, rendu conforme aux règles de `ValidateUsername` ; puis compte sans mot de passe, connecté | Nom pris ou invalide : message, la saisie peut être corrigée |
| Identité liée | Identité connue | Connexion, arrivée dans le groupe par défaut | Aucune erreur |
| Double création | Deux `complete-signup` simultanés pour la même identité | Un seul compte ; aucun compte orphelin | L'autre reçoit une erreur claire |
| `state` incorrect | Absent, inconnu, expiré, déjà utilisé, ou différent du cookie | Ni compte ni session ; retour à la page de connexion avec un message | 400 côté API |
| `id_token` incorrect | `aud`, `nonce`, `iss` ou signature non conforme | Ni compte ni session | 401 côté API |
| Refus chez Google | `error=access_denied` au retour | Retour à la page de départ, message neutre | Aucune erreur serveur |
| Google ou Redis indisponible | Échec réseau, Redis absent | Message « réessaie plus tard » ; la connexion par mot de passe fonctionne | 503 |
| Liaison | Membre connecté, identité libre | Google lié, visible dans les paramètres | Aucune erreur |
| Liaison impossible | Identité déjà liée à un autre compte, ou compte ayant déjà une identité Google | Rien ne change | 409, message clair |
| Liaison détournée | Compte différent, ou déconnecté, au retour | Rien n'est lié | 401 ou 403 |
| Déliaison | Compte avec un mot de passe | Google délié | Aucune erreur |
| Déliaison du dernier moyen | Pas de mot de passe, une seule identité | Refusée, même avec des requêtes simultanées | 409, invite à définir un mot de passe |
| Login par mot de passe | Compte sans mot de passe | Même réponse que pour un mauvais mot de passe | 401 identique |
| Définir un mot de passe | Compte sans mot de passe, connecté | Défini sans demander l'actuel ; les effets existants du changement de mot de passe s'appliquent | Compte ayant un mot de passe : l'actuel reste obligatoire |
| Depuis une invitation | Bouton Google sur `/join/[token]` | Retour sur l'invitation après connexion ou création du compte, pour l'accepter | Aucune erreur |
| Destination de retour | `redirectTo` externe, y compris `//hote` ou `/\hote` | Retour à l'accueil | Aucune erreur |

</intent-contract>

## Code Map

- `backend/config/config.go`, `.env.example`, `docker-compose*.yml` -- configuration. Vérifier que les variables atteignent le backend en production.
- `backend/main.go` (`newRouter`, `routerDeps`), `backend/main_test.go` -- routes et table des politiques.
- `backend/api/service/user_service.go` -- `Signup`, `Login` (session construite deux fois à l'identique), `UpdatePassword`.
- `backend/api/repository/user_repository.go` -- `password_hash` lu dans une `string` : à rendre compatible avec `NULL`. `UpdatePassword` révoque déjà les tokens d'accès personnels.
- `backend/api/repository/errors.go`, `ErrDuplicateUsername` -- traduction des violations d'unicité.
- `backend/cache/cache.go` -- ses fonctions avalent les erreurs : inutilisables pour un `state`, qui doit échouer si Redis échoue. `miniredis` est déjà utilisé dans les tests.
- `backend/api/handler/user_handler.go`, `backend/api/apierror/` -- erreurs typées.
- `backend/api/handler/info_handler.go` -- profil renvoyé au frontend, mis en cache dans Redis.
- `frontend/src/hooks.server.ts` -- `/login` et `/signup` sautent la lecture de la session ; vérifier l'effet sur les nouvelles routes.
- `frontend/src/routes/(auth)/{login,signup}/`, `frontend/src/routes/(public)/join/[token]/` -- cookies de session et boutons. Extraire la pose des cookies dans `frontend/src/lib/server/session.ts`.
- `frontend/src/routes/(app)/settings/account/`, `frontend/src/lib/components/account/` -- paramètres du compte, modèle : `ApiTokensSection.svelte`.
- `frontend/tests/server/`, `frontend/tests/auth*` -- modèles de tests.
- `ARCHITECTURE.md`, `README.md`, `backend/README.md`, `backend/postman/` -- documentation.

## Tasks & Acceptance

**Execution:**
- `backend/db/migrations/000014_create_user_identities.{up,down}.sql` -- table `user_identities` (unicité `(provider, provider_user_id)` et `(user_id, provider)`), `users.password_hash` nullable. Le retour arrière échoue proprement s'il reste des comptes sans mot de passe, sans rien supprimer.
- `backend/auth/oauth/` -- interface `Provider` et implémentation Google ; découverte OIDC à la première utilisation, avec délai maximal.
- Backend (config, repository, mocks, service, handlers, routes) -- `POST /api/auth/google/{start,callback,complete-signup}`, `POST` et `DELETE /api/user/identities/google`, lecture des moyens de connexion du compte.
- Tests Go -- service avec fournisseur simulé et `miniredis` pour chaque ligne de la matrice ; implémentation Google contre un serveur OIDC local signé dans le test (mauvais `aud`, `nonce`, `iss`, signature, expiration) ; repository en test d'intégration.
- Frontend -- routes `/auth/google` et `/auth/google/callback`, page du nom d'utilisateur, boutons conditionnels, section « Connexion » des paramètres, formulaire « Définir un mot de passe ».
- `frontend/tests/` -- tests serveur : cookie de `state`, refus, cookies de session, destination de retour. Un test Playwright : sans configuration, boutons absents et connexion classique intacte. Écrit mais non lancé.
- `CHANGELOG.md` (`### Ajouté`, lien vers #95) et documentation, dont la création du client Google.

**Acceptance Criteria:**
- Given aucune variable `GOOGLE_*`, when l'application démarre, then tout fonctionne comme avant et toutes les vérifications passent.
- Given un compte existant avec mot de passe, when la migration est appliquée, then sa connexion et son changement de mot de passe sont inchangés.

## Spec Change Log

- Après relecture : email informatif rétabli (demandé par l'issue, oublié par la spec) ; mot de passe actuel exigé pour lier ou délier.

## Review Triage Log

Quatre relectures (sécurité à l'aveugle, cas limites, vérifications, conformité à l'issue).

**À corriger**
- high : contrat JSON Go/SvelteKit, interface avec Google activé et passage des appels serveur par le proxy, sans test.
- medium : lier ou délier Google sans mot de passe depuis une session volée.
- medium : blocage du proxy contournable par un chemin encodé (`x%2F..%2Fauth`).
- medium : double envoi du nom d'utilisateur, qui peut finir sur la page de connexion.
- medium : email de l'issue écarté ; chemins des cookies, limite de débit, configuration partielle et redirection après inscription sans test.
- low : mauvais compte Google lié sans choix ; invitation perdue après 10 minutes ; même faille `//hote` dans la modification d'une chanson.

**Reporté**
- medium : définir un premier mot de passe depuis une session volée sur un compte sans mot de passe. Demande une nouvelle confirmation par Google.
- medium : les autres sessions survivent à un changement de mot de passe ou à une déliaison (#144).
- low : migration `down` jamais exécutée ; limite de débit partagée entre personnes d'un même réseau ; deux onglets simultanés.

## Design Notes

- `redirectTo` n'est aujourd'hui vérifié que par `startsWith('/')` dans l'action de login, ce qui laisse passer `//hote`. La vérification partagée corrige aussi ce cas.
- Le bouton Google est un lien ou formulaire vers une route SvelteKit : le navigateur n'appelle jamais le backend directement.

## Verification

**Commands:**
- `cd backend && go build ./... && go vet ./... && go mod tidy` -- expected: aucune erreur, `go.mod` propre
- `make test-backend` et `make test-unit` -- expected: tous les tests passent
- `cd frontend && npm run check && npm run build` -- expected: 0 erreur
- `cd frontend && npx eslint <fichiers modifiés>` -- expected: aucune erreur nouvelle

## Auto Run Result

Statut : `done`. Tous les points « À corriger » sont traités, avec un test vérifié par panne volontaire pour chacun. En local : 320 tests Go, 162 tests Vitest, svelte-check, build et ESLint passent. Seconde relecture recommandée mais non faite (limite de consommation). Jamais exécutés en local : SQL, scénario Playwright, connexion réelle avec Google.
