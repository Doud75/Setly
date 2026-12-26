---
title: 'Ajouter et confirmer son adresse email'
type: 'feature'
created: '2026-12-26'
status: 'in-review'
baseline_revision: '1ba160b0110f65b6504145d6ed112496d2e7d7f6'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md']
warnings: ['Branche partie de celle de #144 (PR 153). La migration 000016 est prise par la PR 156 (#149) : utiliser 000017.']
deferred: []
---

<intent-contract>

## Intent

**Problem:** Les comptes n'ont pas d'email. Un membre qui oublie son mot de passe ne peut pas récupérer son compte.

**Approach:** Chaque membre peut ajouter un email facultatif, confirmé par un lien reçu à cette adresse. Seul un email confirmé servira à la récupération, qui sera développée dans #148.

## Boundaries & Constraints

**Always:**
- SMTP derrière une interface, avec la bibliothèque standard, une connexion chiffrée obligatoire (TLS direct ou STARTTLS) et un délai maximal. Sans configuration complète : routes absentes, champs et messages masqués, tout le reste fonctionne.
- L'adresse publique du site, utilisée dans les liens, vient de la configuration, jamais de la requête.
- Lien valable 24 h, à usage unique, aléatoire, stocké haché. Une seule demande en attente par compte : la dernière remplace les autres.
- Le token est dans le fragment de l'URL (`#`), pour ne jamais atteindre un serveur ou ses journaux. La page le retire de la barre d'adresse et confirme seulement après un clic : un antivirus de messagerie qui ouvre le lien ne doit rien confirmer.
- L'email confirmé est unique sans tenir compte de la casse, garanti par la base. Une demande en attente ne réserve pas l'adresse.
- Adresse déjà confirmée ailleurs : même réponse et même envoi que pour une adresse libre. Le refus n'apparaît qu'à l'ouverture du lien.
- Ajouter, changer ou retirer : mot de passe demandé si le compte en a un, avec le même compteur d'essais que la liaison Google. Renvoyer la confirmation ne le demande pas.
- Créer une demande revérifie sous le verrou du compte que la session n'est pas antérieure au dernier changement de mot de passe. Changer de mot de passe supprime la demande en attente, dans la même transaction.
- L'ancienne adresse reste active jusqu'à la confirmation, puis reçoit un avertissement. Le retrait d'une adresse confirmée l'avertit aussi.
- Envois limités par compte, par adresse IP et par adresse destinataire.
- Routes du compte interdites aux tokens d'accès personnels.
- Ni token, ni adresse, ni identifiant SMTP dans les journaux ou les messages d'erreur, erreurs du serveur SMTP comprises.
- Contenu des emails en texte brut, en français, avec le nom du compte concerné. Aucune donnée saisie ne peut ajouter un en-tête ou un destinataire.
- Migration `000017`.

**Never:**
- Développer la récupération de mot de passe, reprendre l'email Google, ou rendre l'email obligatoire.
- Bloquer ou faire échouer une inscription à cause de l'email, sauf si son format est invalide.
- Lancer Docker, une suite E2E ou `npm run format` ; ajouter une dépendance ; envoyer un vrai email.

## I/O & Edge-Case Matrix

| Scenario | Input / State | Expected Output / Behavior | Error Handling |
|----------|--------------|---------------------------|----------------|
| Ajouter | Bon mot de passe, adresse valide | Email envoyé, état « en attente » | — |
| Confirmer | Lien valide, connecté ou non, sur n'importe quel appareil | Email confirmé | — |
| Lien expiré, déjà utilisé, remplacé ou inconnu | — | Rien ne change, message clair | Même réponse pour tous |
| Adresse confirmée entre-temps par un autre compte | Lien valide | Rien ne change, message clair | Conflit |
| Deux comptes confirment la même adresse en même temps | — | Un seul réussit | Conflit pour l'autre |
| Changer d'adresse | Email déjà confirmé | L'ancienne reste active, puis est avertie | — |
| Mauvais mot de passe | — | Rien ne change, aucun envoi | Erreur ; bloqué après la limite d'essais |
| Compte Google sans mot de passe | — | Pas de mot de passe demandé | — |
| Retirer | Confirmé ou en attente | Les deux sont supprimés | — |
| Envoi impossible | Serveur SMTP en panne | L'interface le dit et propose de renvoyer | Journalisée sans adresse |
| Inscription avec email | Adresse valide | Compte créé sans attendre l'envoi, état « en attente » | L'échec d'envoi n'empêche rien |
| Inscription sans email | — | Comme aujourd'hui | — |
| Message d'incitation | Connecté, sans email confirmé | Affiché, masquable 30 jours sur l'appareil | — |
| Limite d'envois atteinte | — | Refus, demande précédente inchangée | 429 |

</intent-contract>

## Code Map

- `backend/config/config.go`, `.env.example`, `backend/main.go` -- configuration facultative, sur le modèle de Google.
- `backend/api/service/identity_service.go` -- `confirmPassword`, à partager ; `backend/cache/cache.go` -- compteurs.
- `backend/api/repository/user_repository.go` -- `ChangePassword`, `requireCurrentSession`, `lockUserSessions`.
- `backend/api/middleware/` -- `DenyPAT`, limitation par adresse IP ; table des routes de `backend/main_test.go`.
- `backend/api/service/user_service.go`, `frontend/src/routes/(auth)/signup/` -- inscription.
- `frontend/src/routes/(app)/settings/account/`, `frontend/src/routes/(app)/+layout.*`, `frontend/src/hooks.server.ts` -- compte et message d'incitation.
- `frontend/src/routes/(public)/join/` -- modèle de page publique ; `frontend/src/lib/server/currentSession.ts` -- sessions refusées ; `frontend/src/lib/server/google.ts` -- fonctionnalité facultative côté frontend.
- `README.md`, `ARCHITECTURE.md`, `backend/README.md`, `backend/postman/`, `CHANGELOG.md`.

## Tasks & Acceptance

**Execution:**
- Migration, envoi SMTP, repository, service, routes et mocks, puis inscription, « Mon Compte », message d'incitation et page de confirmation, selon le contrat.
- Suppression périodique des demandes expirées, avec les nettoyages existants.
- Tests unitaires pour chaque ligne de la matrice, avec un envoi simulé ; test de l'envoi SMTP contre un faux serveur local en mémoire, refus d'une connexion non chiffrée compris ; tests d'intégration pour l'unicité, la concurrence et le changement de mot de passe ; test que rien de sensible n'est journalisé.
- `README.md` : configuration SMTP, avec les prérequis du mainteneur (service d'envoi, DNS, politique de confidentialité).
- `CHANGELOG.md` sous `## [Non publié]`, lien vers #147.

**Acceptance Criteria:**
- Given aucune configuration SMTP, when l'application démarre, then rien ne mentionne l'email dans l'interface et tous les tests passent.
- Given une demande créée par un intrus, when le membre change son mot de passe, then le lien de l'intrus ne confirme plus rien.

## Spec Change Log

## Review Triage Log

## Design Notes

- Un compte Google sans mot de passe peut ajouter un email avec sa seule session. #154 et #148 devront en tenir compte avant que cet email permette une récupération.

## Verification

- `cd backend && go build ./... && go vet ./...`, `make test-backend`, `make test-unit`, `cd frontend && npm run check && npm run build`, ESLint sur les fichiers modifiés -- expected: aucune erreur
