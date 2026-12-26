---
title: "Demander l'accord d'un membre avant de l'ajouter à un groupe"
type: 'feature'
created: '2026-12-26'
status: 'done'
baseline_revision: '7610c19b46d17f27699120a6b646d21db9f10cf2'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md']
warnings: ['La PR 153 (#144), encore ouverte, utilise la migration 000015 et ajoute une colonne à la table des routes de main_test.go : elle doit être fusionnée avant.']
deferred: ['Quitter un groupe non actif quitte le groupe actif (#155)']
---

<intent-contract>

## Intent

**Problem:** Un admin peut ajouter un compte existant à son groupe en tapant son nom d'utilisateur, sans l'accord de la personne.

**Approach:** Pour un compte existant, créer une invitation en attente que seul son destinataire peut accepter ou refuser depuis `/dashboard`. L'admin voit les invitations en attente de son groupe et peut les annuler.

## Boundaries & Constraints

**Always:**
- Une invitation en attente ne donne aucun droit : ni accès au groupe, ni présence parmi ses membres, y compris pour les tokens d'accès personnels.
- Une seule invitation par couple groupe et compte, garantie par la base. Réinviter réussit sans créer de doublon.
- Le destinataire vient de la session, jamais de la requête. Une invitation inexistante et celle d'un autre compte donnent la même réponse (404).
- Accepter supprime l'invitation et crée l'appartenance dans une seule transaction. Le rôle est toujours `member`.
- Le destinataire voit seulement le nom du groupe et celui de l'admin qui invite. L'admin voit le nom d'utilisateur invité et la date.
- Lister et annuler côté groupe : réservé aux admins de ce groupe, et limité à ses propres invitations.
- Toutes les nouvelles routes sont interdites aux tokens d'accès personnels.
- Premier groupe accepté : il devient le groupe par défaut, et les cookies de groupes sont mis à jour, comme après un lien d'invitation.
- Migration `000016` : table dédiée, supprimée en cascade avec le groupe ou le compte invité ; l'invitation survit à la suppression du compte qui invite.

**Never:**
- Changer les liens `/join/[token]`, la création d'un compte par un admin, ou les membres actuels.
- Envoyer un email ou une notification ; faire expirer ces invitations.
- Lancer Docker, une suite E2E ou `npm run format` ; ajouter une dépendance.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Inviter un compte existant | Admin, nom d'utilisateur connu | Invitation en attente ; la page des membres le dit clairement et l'affiche dans une liste séparée | — |
| Inviter un membre du groupe | — | Refus actuel inchangé | Erreur actuelle |
| Inviter un nom inconnu, par l'API | Avec mot de passe | Compte créé et ajouté, comme aujourd'hui | — |
| Inviter un nom inconnu, depuis la page | Nom d'utilisateur seul | Rien n'est créé ; la page renvoie vers le lien d'invitation | Message d'erreur |
| Réinviter, ou deux admins en même temps | Invitation déjà en attente | Réussite, une seule invitation | — |
| Accepter | Destinataire | Membre du groupe, invitation supprimée, groupe visible dans le tableau de bord | — |
| Refuser | Destinataire | Invitation supprimée, aucun accès ; l'admin peut réinviter | — |
| Répondre à la place d'un autre | Autre compte, même admin du groupe | Rien ne change | 404 |
| Accepter alors que l'admin annule | Simultané | Soit membre, soit annulée, jamais les deux | 404 pour le perdant |
| Accepter après avoir rejoint par un lien | Déjà membre | Rôle inchangé, invitation supprimée, réussite | — |
| Rejoindre par un lien avec une invitation en attente | — | Membre, et l'invitation n'apparaît plus | — |
| Aucune invitation | — | Rien ne s'affiche en plus | — |
| Chargement des invitations en échec | Erreur du backend | Le reste de la page fonctionne | Journalisée côté serveur |

</intent-contract>

## Code Map

- `backend/api/service/user_service.go` -- `InviteMember` ; `backend/api/handler/band_handler.go` -- sa réponse.
- `backend/api/service/invitation_service.go`, `backend/api/repository/invitation_repository.go`, `backend/api/handler/invitation_handler.go` -- liens d'invitation, modèle à suivre.
- `backend/api/repository/user_repository.go` -- `AddUserToBand`, `CreateUserAndAddToBand`, `SetDefaultBand`.
- `backend/main.go` et la table des routes de `backend/main_test.go` -- routes et accès des tokens personnels.
- `frontend/src/routes/(app)/dashboard/`, `frontend/src/routes/(app)/settings/members/`, `frontend/src/routes/(public)/join/[token]/+page.server.ts` -- cookies de groupes après acceptation.
- `frontend/tests/settings/members.spec.ts`, `frontend/tests/group/dashboard.spec.ts`, `frontend/tests/invitation/join.spec.ts` -- E2E à adapter ou à prendre comme modèle.
- `backend/api/repository/*_integration_test.go` -- modèle de tests d'intégration.
- `ARCHITECTURE.md`, `backend/README.md`, `backend/postman/`, `CHANGELOG.md`.

## Tasks & Acceptance

**Execution:**
- Migration, repository, service, handlers, routes et mocks, puis les deux pages, selon le contrat.
- La réponse de l'ajout d'un membre distingue « ajouté » et « invité » ; vérifier tout ce qui la consomme.
- Tests unitaires pour chaque ligne de la matrice ; tests d'intégration pour l'unicité, l'isolation, la cascade et l'annulation simultanée ; scénario Playwright invitation → acceptation, écrit mais non lancé. Adapter les scénarios existants qui supposent un ajout immédiat.
- `CHANGELOG.md` sous `## [Non publié]`, lien vers #149.

**Acceptance Criteria:**
- Given un compte invité qui n'a pas répondu, when il envoie `X-Band-ID` avec ce groupe, then l'accès est refusé.
- Given un compte sans aucun groupe, when il est invité, then il voit l'invitation sur `/dashboard` et peut l'accepter.

## Spec Change Log

- Le formulaire d'invitation par nom, absent depuis #38, est nécessaire au contrat. Il ne propose pas de mot de passe, car #38 avait retiré la création de compte de l'interface.

## Review Triage Log

Une relecture, sécurité et conformité : contrat tenu, aucun point high ou medium.

- low, corrigé : erreur 500 en rejoignant par un lien pendant l'acceptation de l'invitation.
- low, corrigé : un premier groupe pouvait ne pas devenir le groupe par défaut.
- low, corrigé : liste des groupes du tableau de bord périmée après rechargement.
- low, corrigé : tests manquants (invitation affichée à un membre d'un autre groupe, options des cookies).
- Hors périmètre, bug existant : #155.

## Design Notes

- L'admin sait toujours si un nom d'utilisateur existe, car un nom inconnu demande un mot de passe. L'issue le constate sans en faire un critère ; à signaler dans la PR.

## Verification

- `cd backend && go build ./... && go vet ./...`, `make test-backend`, `make test-unit`, `cd frontend && npm run check && npm run build`, ESLint sur les fichiers modifiés -- expected: aucune erreur

## Auto Run Result

Statut : `done`. En local : build, vet, tests Go, 203 tests Vitest, svelte-check et build passent. SQL et scénarios Playwright exécutés par la CI de la PR. Les corrections n'ont pas eu de seconde relecture indépendante.
