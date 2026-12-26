---
title: "Déconnecter les autres appareils lors d'un changement de mot de passe"
type: 'feature'
created: '2026-12-26'
status: 'done'
baseline_revision: '7610c19b46d17f27699120a6b646d21db9f10cf2'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md']
warnings: []
deferred: ['Confirmation Google avant un premier mot de passe (#154)', 'Limite des essais du mot de passe actuel (#152)']
---

<intent-contract>

## Intent

**Problem:** Changer de mot de passe ne ferme aucune session. Un intrus déjà connecté garde son accès jusqu'à 180 jours, et peut recréer un token d'accès personnel juste après leur révocation.

**Approach:** Au changement de mot de passe, fermer toutes les sessions du compte et en ouvrir une nouvelle pour l'appareil qui fait la demande. Pendant la demi-heure où d'anciens JWT restent valables, leur interdire de créer un token d'accès.

## Boundaries & Constraints

**Always:**
- Une seule transaction, sous le verrou utilisateur déjà pris par les créations de session : mot de passe, date du changement, révocation des tokens d'accès, suppression de tous les refresh tokens (remplacés compris), nouvelle session. Tout réussit ou rien ne change.
- La nouvelle session n'est ouverte que si la requête présente un refresh token du **même compte**, accepté selon les mêmes règles que le renouvellement (expiration, délai de grâce). Sinon toutes les sessions sont fermées et aucune n'est ouverte : un JWT de 30 minutes ne doit pas se changer en session de 180 jours.
- Même comportement pour un premier mot de passe défini sur un compte créé avec Google.
- `POST /api/user/api-tokens` refuse (401) tout JWT émis avant le dernier changement de mot de passe, ou sans date d'émission si le mot de passe a déjà changé. Le JWT de la nouvelle session doit passer, même émis dans la même seconde.
- Un JWT antérieur au dernier changement de mot de passe est refusé (401) sur toutes les routes de compte et de groupe interdites aux tokens d'accès personnels (`DenyPAT`), par un contrôle commun : une lecture en base par requête, sur ces routes seulement.
- La fin d'une liaison Google revérifie cette date sous le verrou du compte, comme la création d'un token d'accès : une liaison commencée avant le changement ne peut pas aboutir après.
- Les refresh tokens ne sont ni journalisés ni renvoyés au navigateur : le serveur SvelteKit lit le cookie, et pose les nouveaux avec la fonction de session existante.
- Migration `000015`, avec une colonne nullable : NULL signifie « jamais changé depuis cette version ».

**Never:**
- Lire la base pour valider un JWT sur les autres routes (setlists, chansons, interludes, lectures).
- Modifier la rotation, le délai de grâce ou les durées de session.
- Lancer Docker, une suite E2E ou `npm run format` ; ajouter une dépendance.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Changement sur A, B connecté | Bon mot de passe, refresh token de A | A reste connecté avec une nouvelle session, groupe actif inchangé ; le prochain renouvellement de B est refusé | B : 401 |
| Ancien refresh token de A | Présenté après le changement, même dans les 60 secondes | Refusé | 401 |
| Refresh token absent, inconnu, expiré ou d'un autre compte | Bon mot de passe | Mot de passe changé, toutes les sessions fermées, aucune ouverte ; le navigateur arrive sur la page de connexion avec un message de réussite | Aucune erreur |
| Mauvais mot de passe actuel, ou nouveau mot de passe invalide | — | Rien n'est changé ni révoqué | Erreurs actuelles |
| Renouvellement de B simultané au changement | Deux transactions | B ne garde aucune session, quel que soit l'ordre | 401 côté B |
| Connexion simultanée avec l'ancien mot de passe | Mot de passe vérifié avant le changement, session créée après | Aucune session ne survit | 401 |
| Ancien JWT | Création d'un token d'accès | Refusée | 401 |
| Ancien JWT | Routes `DenyPAT` : tokens, liaison Google, invitations, membres, groupes | Refusé | 401 |
| Ancien JWT | Autres routes | Inchangé, jusqu'à 30 minutes | — |
| Autres comptes | — | Sessions et tokens intacts | — |

</intent-contract>

## Code Map

- `backend/api/repository/user_repository.go` -- `writePassword`, `UpdatePassword`, `SetInitialPassword`.
- `backend/api/repository/refresh_token_repository.go` -- `lockUserSessions`, `insertSession`, `RotateRefreshToken`, `CreateUserSession`.
- `backend/api/service/user_service.go` -- `UpdatePassword`, `Login`, `newSession` ; `backend/api/service/auth_service.go` -- règles d'acceptation d'un refresh token, à réutiliser.
- `backend/auth/jwt.go`, `backend/api/middleware/auth.go` -- date d'émission du JWT et contexte de la requête.
- `backend/api/service/api_token_service.go`, `backend/api/handler/api_token_handler.go` -- création d'un token d'accès.
- `frontend/src/routes/(app)/settings/account/` -- actions `changePassword` et `setPassword`, texte sous le formulaire ; `frontend/src/lib/server/session.ts` -- cookies.
- `frontend/src/hooks.server.ts` -- cache de renouvellement de 60 secondes en mémoire : vérifier qu'il ne rouvre pas l'accès de B au-delà de la durée d'un JWT.
- `frontend/tests/settings/`, `frontend/tests/server/`, tests d'intégration des repositories -- modèles de tests.
- `ARCHITECTURE.md`, `backend/README.md`, `backend/postman/`, `CHANGELOG.md`.

## Tasks & Acceptance

**Execution:**
- Migration, repository, service, handler et frontend selon le contrat ; mocks régénérés.
- « Mon Compte » : indiquer que les autres appareils seront déconnectés, en plus de l'avertissement existant sur les tokens.
- Tests unitaires pour chaque ligne de la matrice ; tests d'intégration pour l'atomicité, les cas simultanés et l'isolation des comptes ; clés JSON de la réponse vérifiées telles quelles ; scénario Playwright à deux navigateurs, écrit mais non lancé.
- `CHANGELOG.md` sous `## [Non publié]`, lien vers #144.

**Acceptance Criteria:**
- Given un membre qui vient de changer son mot de passe, when il crée aussitôt un token d'accès, then la création réussit.

## Spec Change Log

- Après relecture : contrôle de la date du JWT étendu aux routes `DenyPAT`, et à la fin d'une liaison Google sous verrou.

## Review Triage Log

Deux relectures : sécurité, puis conformité et tests. Contrat initial tenu.

- high, à corriger : une liaison Google commencée avant le changement pouvait aboutir après, avec un ancien JWT.
- medium, à corriger : un ancien JWT d'admin pouvait encore inviter ou promouvoir un complice dans un groupe.
- medium, à corriger : un compte Google déjà lié survit au changement sans que le membre en soit averti.
- low, à corriger : aucun test ne vérifie que la date du changement est lue sous le verrou.
- Reporté : premier mot de passe défini sans confirmation (issue dédiée) ; essais illimités du mot de passe actuel (#152).

## Design Notes

- L'issue proposait de garder le refresh token courant. Une nouvelle session est préférable : elle ferme aussi l'accès à quiconque aurait copié ce token, et fournit un JWT postérieur au changement.

## Verification

- `cd backend && go build ./... && go vet ./...`, `make test-backend`, `make test-unit`, `cd frontend && npm run check && npm run build`, ESLint sur les fichiers modifiés -- expected: aucune erreur

## Auto Run Result

Statut : `done`. Tous les points « à corriger » sont traités. En local : 372 tests Go, 218 tests Vitest, svelte-check, build et ESLint passent. SQL et scénarios Playwright exécutés par la CI de la PR 153. Les corrections n'ont pas eu de seconde relecture indépendante, seulement celle de l'agent principal.
