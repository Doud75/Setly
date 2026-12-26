# Architecture de Setly

Ce document est la carte du projet pour quelqu'un qui le découvre. Il explique comment les pièces s'assemblent et pourquoi, pas comment installer le projet — pour ça, voir le [README](README.md), et pour contribuer, [CONTRIBUTING.md](CONTRIBUTING.md).

## Vue d'ensemble

Le dépôt est un **monorepo** contenant deux applications qui se déploient ensemble :

```
.
├── backend/        API REST en Go, sans framework
├── frontend/       Application SvelteKit (PWA)
├── make/           Cibles Makefile réparties par domaine (docker, db, tests)
└── docker-compose*.yml
```

Quatre services tournent en développement : `frontend`, `backend`, `db` (PostgreSQL) et `redis`, plus un service éphémère `migrator` qui applique les migrations au démarrage.

## Le point le plus important : le navigateur n'appelle jamais le backend

C'est la décision de conception la moins évidente, et celle qui déroute le plus vite quelqu'un qui arrive sur le projet.

```
┌───────────┐   fetch('/api/…')    ┌──────────────────┐   HTTP + en-têtes   ┌──────────────┐
│ Navigateur│ ───────────────────► │ Serveur SvelteKit│ ──────────────────► │  Backend Go  │
│           │                      │    (Node.js)     │  Authorization      │              │
│  cookies  │ ◄─────────────────── │                  │  X-Band-ID          │              │
│ httpOnly  │                      └──────────────────┘                     └──────────────┘
└───────────┘                                                                       │
                                                                                    ▼
                                                                          PostgreSQL + Redis
```

Le serveur SvelteKit joue le rôle de **proxy authentifiant**. Concrètement :

- Les tokens JWT vivent dans des cookies gérés côté serveur (`jwt_token`, `refresh_token`). Le JavaScript qui tourne dans le navigateur n'y a jamais accès et ne voit jamais de token.
- `frontend/src/routes/api/[...slug]/+server.ts` intercepte toute requête vers `/api/*`, la relaie au backend Go, et injecte au passage les en-têtes `Authorization` et `X-Band-ID` à partir de `event.locals`.
- Le backend Go n'est donc **pas exposé publiquement** : seul le conteneur frontend le joint, via le réseau Docker interne.

Conséquence pratique quand tu développes : côté client, tu appelles simplement `/api/songs`. Tu n'ajoutes jamais d'en-tête d'authentification à la main — c'est le proxy qui s'en charge.

## Backend — Go, sans framework

`backend/main.go` câble toutes les dépendances (`newApp`) et enregistre les routes sur le `net/http.ServeMux` standard. Toutes les routes sont préfixées par `/api/`.

### Découpage en couches

```
handler/     ← parse la requête HTTP, appelle le service, renvoie la réponse
   ↓
service/     ← logique métier, règles, orchestration
   ↓
repository/  ← accès PostgreSQL via pgx/v5
```

Chaque couche ne connaît que la suivante. Les services dépendent d'**interfaces** de repository, pas d'implémentations : c'est ce qui permet de les tester unitairement avec les mocks de `api/repository/mocks/`, sans base de données.

| Dossier | Rôle |
|---|---|
| `api/handler/` | Handlers HTTP |
| `api/service/` | Logique métier |
| `api/repository/` | Accès aux données (`mocks/` pour les tests) |
| `api/model/` | Structures des entités (`Song`, `Setlist`, `Band`, `User`, `Interlude`, `Invitation`…) |
| `api/apierror/` | Système d'erreurs typées |
| `api/middleware/` | Authentification, autorisation, limitation de débit |
| `auth/` | Création et validation des JWT, hachage des mots de passe, fournisseur Google (`oauth/`) |
| `mailer/` | Envoi d'emails en SMTP, derrière une interface |
| `cache/` | Client Redis |
| `config/` | Chargement des variables d'environnement |
| `db/migrations/` | Migrations SQL `golang-migrate` |
| `db/seed/` | Jeu de données pour les tests E2E |

### Gestion des erreurs

Les handlers **retournent une `error`** au lieu d'écrire eux-mêmes une réponse d'échec. Ils sont enveloppés par `handler.Wrap()`, qui traduit l'erreur en réponse JSON.

Les erreurs métier sont des `apierror.AppError`, qui portent :

- `Code` — un identifiant stable, exploitable par le frontend
- `HTTPStatus` — le code HTTP à renvoyer
- `IsUserError` — distingue une erreur imputable à l'utilisateur (à afficher tel quel) d'une erreur interne (à logger, à masquer)

En pratique : si tu écris un handler, retourne une `apierror` plutôt que d'appeler `http.Error`. Tu gagnes la sérialisation, le bon statut et le bon niveau de log gratuitement.

### Authentification et contexte de groupe

Deux middlewares d'authentification, selon ce dont la route a besoin. Tous deux acceptent un JWT de session ou un [token d'accès personnel](#tokens-daccès-personnels) :

- **`JWTAuthUserOnly`** — valide le token et identifie l'utilisateur. Suffisant pour les routes qui ne dépendent d'aucun groupe (profil, liste des groupes de l'utilisateur…).
- **`JWTAuth`** — valide le token **et** exige un en-tête `X-Band-ID`. Le middleware vérifie que l'utilisateur appartient bien à ce groupe, puis attache l'appartenance et le rôle au contexte de la requête. Si l'URL contient `{bandId}`, il doit être identique à `X-Band-ID`, sinon la réponse est `400`.
- **`AdminOnly`** — s'empile par-dessus `JWTAuth` pour les actions réservées aux administrateurs du groupe.

> ⚠️ **Règle de sécurité à ne pas enfreindre.** L'identifiant du groupe doit toujours être lu **depuis le contexte de la requête**, jamais depuis le corps ou les paramètres d'URL. Lire un `band_id` fourni par le client permettrait à un utilisateur d'accéder aux données d'un groupe auquel il n'appartient pas. C'est le principal vecteur de fuite dans une application multi-tenant comme celle-ci.

### Tokens d'accès personnels

Un script ou un assistant s'authentifie avec un token d'accès personnel (PAT), créé et révoqué depuis « Mon Compte » et envoyé en `Authorization: Bearer setly_…`. Le token est lié à son propriétaire : sur les routes de groupe (`JWTAuth`), `X-Band-ID` et l'appartenance sont vérifiés à chaque requête, comme avec un JWT, et `AdminOnly` s'applique. Les routes `JWTAuthUserOnly`, comme `GET /api/user/info`, ne font pas cette vérification dans le middleware.

- **Stockage** — la table `api_tokens` ne contient que le SHA-256 du token et un préfixe affichable. Le clair n'est renvoyé qu'une fois, à la création.
- **Validité** — relue en base à chaque requête, sans cache : une révocation est immédiate. Changer de mot de passe révoque tous les tokens du compte. Un token inconnu, expiré ou révoqué reçoit `401`.
- **Scopes** — `songs:read`, `songs:write`, `setlists:read`, `setlists:write`, `interludes:read`, `interludes:write`, `bands:read`. L'écriture implique la lecture du même domaine. `setlists:read` donne aussi accès aux morceaux et interludes contenus dans les setlists (titre, tonalité, liens, script), même sans `songs:read` ni `interludes:read`. Un token valide sans le bon scope reçoit `403` avec le code `INSUFFICIENT_SCOPE`.
- **Débit** — 5 requêtes par tranche de 12 secondes et par token (`429` au-delà, code `RATE_LIMITED`), sans effet sur les autres tokens ni sur les sessions.

Chaque route protégée déclare dans `backend/main.go` le scope qu'elle exige (`middleware.RequireScope`) ou qu'elle refuse tous les PAT (`middleware.DenyPAT`, qui exige aussi une session postérieure au [dernier changement de mot de passe](#changement-de-mot-de-passe)). La valeur zéro refuse, et `main_test.go` échoue si une route n'est pas répertoriée. La gestion des tokens, le mot de passe et l'administration des groupes sont fermés aux PAT.

### Changement de mot de passe

`PUT /api/user/password` ferme toutes les sessions du compte et révoque ses tokens d'accès, y compris quand un compte créé avec Google définit son premier mot de passe. `ChangePassword` fait tout dans une seule transaction, sous le verrou utilisateur que prennent aussi les créations de session. Le mot de passe actuel est vérifié par `confirmPassword`, avec le compteur d'essais partagé avec Google, l'email et les passkeys : un changement échoue donc si Redis ne répond pas. Règles à préserver :

- **Une nouvelle session contre un refresh token valide du même compte.** Sans lui, aucune session n'est ouverte : un JWT de 30 minutes ne doit pas se changer en session de 180 jours. SvelteKit lit le cookie et le transmet ; le proxy `/api/*` ne relaie pas cette route au navigateur, car sa réponse porte la session.
- **Une connexion par mot de passe revérifie le hash sous le verrou** (`CreatePasswordSession`) : l'ancien mot de passe, vérifié juste avant le changement, n'ouvre pas de session juste après.
- **`middleware.DenyPAT` refuse un JWT émis avant le changement** (`401`, code `SESSION_OUTDATED`), en comparant sa date d'émission à `users.password_changed_at` (`NULL` : jamais changé). Cela coûte une lecture en base par requête, sur ces routes seulement : compte, tokens d'accès, liaison Google, passkeys, invitations, membres et groupes, lectures comprises. Le contrôle fait partie de `DenyPAT`, la valeur zéro de `PATAccess` : une route de ce type ne peut pas l'oublier, et `main_test.go` le vérifie route par route. Sur les autres routes, l'ancien JWT reste valable jusqu'à 30 minutes.
- **Créer un token d'accès, lier Google, ajouter ou supprimer une passkey, ou demander la confirmation d'un email revérifie cette date sous le verrou du compte** (`requireCurrentSession` dans `api/repository`) : une demande passée juste avant le changement ne peut pas aboutir après.
- **La date d'émission est précise.** Le claim `iat_us` donne cette date à la microseconde, `iat` s'arrêtant à la seconde.
- **Côté SvelteKit, `SESSION_OUTDATED` recharge la page.** Le proxy retire alors le cookie `jwt_token`, donc la requête suivante renouvelle la session ou mène à la connexion. Les actions qui appellent ces routes sont enveloppées par `requireCurrentSession` (`$lib/server/currentSession.ts`).
- **La confirmation d'email en attente est supprimée** : un intrus a pu la demander. Le lien de réinitialisation aussi. L'email déjà confirmé reste (sauf sur un [compte créé par un admin](#mot-de-passe-oublié)), comme un compte Google lié : « Mon Compte » le montre près du mot de passe et mène à son retrait.
- **Un compte Google lié n'est pas délié, et les passkeys restent** : « Mon Compte » prévient qu'ils permettent toujours de se connecter et mène à leur retrait.
- **L'ordre d'émission compte.** À la connexion et au renouvellement, le JWT est émis avant l'enregistrement de la session ; au changement de mot de passe, après.

### Connexion avec Google

Facultative (variables `GOOGLE_*`). Le navigateur ne parle qu'à Google et au serveur SvelteKit :

1. `POST /auth/google` (SvelteKit) demande un départ au backend, qui génère `state`, `nonce` et PKCE et les garde dans Redis pendant 10 minutes. SvelteKit pose le `state` dans un cookie `httpOnly` et redirige vers Google. Ce cookie et celui de l'inscription durent 1 heure, pour savoir où renvoyer l'utilisateur quand le délai du serveur est passé.
2. `GET /auth/google/callback` refuse un `state` différent de celui du cookie, puis transmet le code au backend. Celui-ci consomme le `state`, échange le code et vérifie l'`id_token`.
3. Une identité connue reçoit la même session qu'un login classique. Une identité inconnue reçoit un `signup_token` à usage unique, gardé dans un cookie `httpOnly`, et choisit son nom sur `/signup/google`.

Règles à préserver :

- **L'identité est le `sub`, jamais l'email**, et rien n'est lié automatiquement. L'email est conservé à titre informatif, montré au seul titulaire du compte et jamais journalisé. Lier Google exige d'être connecté avec le même compte au départ et au retour ; le `state` retient le mode et le compte.
- **Lier ou délier exige le mot de passe actuel**, si le compte en a un. Le backend compte les essais par compte (5 échecs par tranche de 15 minutes, puis `429`) et refuse si Redis ne répond pas.
- **Le `state` et le `signup_token` doivent échouer si Redis échoue** : ils passent par `cache.Store`, `Peek` et `Take` (`Count` pour les essais de mot de passe), pas par `cache.Get` et `Set`, qui ignorent les erreurs.
- **`users.password_hash` peut être `NULL`.** La table `user_identities` porte les identités, et le dernier moyen de connexion d'un compte (mot de passe, Google ou passkey) ne peut pas être retiré.
- **Sans mot de passe, Google confirme les actions sensibles** : définir un mot de passe, ajouter une passkey, ajouter ou changer l'email (`confirmAccount`). Une session volée suffirait sinon à garder un accès au compte. Le passage par Google réutilise `state`, `nonce` et PKCE avec un mode dédié, et doit revenir avec l'identité déjà liée. Le token obtenu vaut 10 minutes, une seule fois, pour ce compte et cette action ; il reste dans un cookie `httpOnly`. Google ne dit pas quand l'utilisateur s'est authentifié : cela ne protège donc pas d'un intrus sur l'appareil où il est déjà connecté à Google.
- **Un compte sans mot de passe ne peut pas délier Google**, même avec une passkey : remplacer l'identité liée suffirait à contourner cette confirmation. Si Google est désactivé, ces actions sont impossibles pour ce compte.
- Le proxy `/api/*` ne relaie pas ces routes au navigateur : seules les routes serveur de SvelteKit les appellent. Le contrôle porte sur le chemin final, décodé et normalisé.
- Les routes publiques répondent `201` tant que personne n'est authentifié : un `200` effacerait le compteur d'échecs de connexion.

### Passkeys

Facultatives (variables `WEBAUTHN_*`). Elles ouvrent une session sur un compte existant, sans en créer. Le navigateur ne parle qu'au serveur SvelteKit, dont les routes `/auth/passkey/*` appellent le backend :

1. `begin` : le backend crée un challenge et le garde 5 minutes dans Redis sous le hash d'un token. SvelteKit met ce token dans un cookie `httpOnly` et ne donne à la page que les options WebAuthn.
2. L'appareil signe. `@simplewebauthn/browser` fait la conversion.
3. `finish` : SvelteKit joint le token du cookie. Le backend consomme le challenge, puis vérifie la réponse avec `go-webauthn`. Une connexion reçoit la même session qu'un login classique.

Règles à préserver :

- **Le challenge est consommé avant toute vérification** (`Take`), même si elle échoue. Il retient son usage et, pour un ajout, le compte et le nom choisi : il ne sert ni à une autre opération, ni à un autre compte. Le cookie le lie au navigateur.
- **L'origine et le domaine viennent de la configuration**, jamais de la requête. La présence et la vérification de l'utilisateur sont exigées : une passkey remplace le mot de passe, pas seulement le nom d'utilisateur.
- **`users.passkey_user_handle` est aléatoire et ne change jamais.** L'appareil le renvoie à la connexion, et il doit être celui du propriétaire de la passkey.
- **Un compteur qui n'avance pas refuse la connexion** et laisse une ligne `[passkey]` dans les journaux : la passkey a pu être copiée. Il est comparé de nouveau dans l'`UPDATE`, pour deux connexions simultanées. Une passkey synchronisée reste à 0.
- **Toute connexion refusée reçoit la même erreur**, `PASSKEY_LOGIN_FAILED`. Ni challenge, ni réponse, ni `credential_id` dans les journaux ; l'insertion passe par `ON CONFLICT`, car PostgreSQL journalise la valeur quand un index refuse une ligne.
- **Ajouter ou supprimer exige le mot de passe actuel**, si le compte en a un. Au plus 10 passkeys par compte, comptées sous le verrou du compte.
- **Un moyen de connexion désactivé ne compte pas** quand on retire un autre moyen : Google et passkeys sont comptés seulement s'ils sont activés.
- **Une seule demande WebAuthn à la fois** (`$lib/passkey.ts`) : le bouton remplace les suggestions du champ, en réutilisant leur challenge. L'ouverture de la page de connexion demande un challenge : cette route a sa propre limite par IP (`LimitRequests`), pour ne pas bloquer les connexions d'un groupe sur le même réseau.
- **Une seule proposition à la fois** dans l'application (`AccountPrompt.svelte`) : celle d'une passkey, faite une fois par appareil après une connexion par mot de passe, passe avant celle de l'email.

### Email de récupération

Facultatif (variables `SMTP_*` et `ORIGIN`). `users.email` ne contient qu'une adresse confirmée ; `email_confirmations` porte la demande en attente, au plus une par compte. Cet email sert à [réinitialiser un mot de passe oublié](#mot-de-passe-oublié).com/Doud75/Setly/issues/148).

1. `PUT /api/user/email` (ou l'inscription) enregistre la demande et envoie un lien `ORIGIN/confirm-email#<token>`, valable 24 heures. À l'inscription, la demande se fait en arrière-plan et n'échoue jamais côté utilisateur.
2. La page lit le token, le retire de la barre d'adresse et attend un clic.
3. `POST /api/auth/email/confirm` consomme la demande et remplace l'email. L'ancienne adresse est avertie, comme après un retrait.

Règles à préserver :

- **Le token reste dans le fragment de l'URL**, que le navigateur n'envoie à aucun serveur. Le service worker ignore cette page : l'URL de la requête, fragment compris, deviendrait une clé de cache. Seul le hash du token est en base. « Mon Compte », qui affiche l'adresse, n'est jamais mis en cache non plus.
- **Ouvrir le lien ne confirme rien** : les antivirus de messagerie ouvrent les liens.
- **L'unicité de l'email confirmé vient de l'index** `users_email_key`, sur `LOWER(email)`. Une confirmation prend un verrou consultatif sur l'adresse et la cherche avant de l'écrire : PostgreSQL journalise l'adresse quand l'index refuse une ligne. Une demande en attente ne réserve rien, et la réponse ne dit jamais que l'adresse est déjà prise : seul le titulaire l'apprend, en confirmant.
- **Ajouter, changer ou retirer exige le mot de passe actuel**, avec le même compteur d'essais que Google. Un compte sans mot de passe confirme avec Google pour ajouter ou changer ; pour retirer, sa session suffit.
- **Envois limités** : 5 par heure et par compte, 20 par heure et par IP (réseau /64 en IPv6), 200 par heure au total, 10 par jour et par boîte destinataire (sans le suffixe `+…`, ni les points pour Gmail). Le compte est fait avant de toucher à la demande précédente, et l'envoi est refusé si Redis ne répond pas. La limite totale atteinte est journalisée une fois par période.
- **La limite par destinataire est muette** : un refus révélerait que d'autres comptes ont demandé cette adresse. La réponse est celle d'un envoi réussi, l'échange avec le serveur SMTP a lieu jusqu'au destinataire (`Sender.Rehearse`) et toute réponse dure au moins 2 secondes. À l'inscription, tout se passe après la réponse.
- **Ni adresse, ni token, ni identifiant SMTP dans les journaux.** Les erreurs de `mailer` ne reprennent que l'étape et le code de la réponse, jamais son texte, qui cite souvent le destinataire.
- **Le frontend suit ce que le backend a activé**, pas les variables, qui peuvent être remplies mais invalides. `GET /api/user/info` porte `has_email` seulement si les emails sont activés ; `hooks.server.ts` le lit déjà à chaque page. Les pages d'inscription et de confirmation, publiques, lisent `GET /api/features`. `has_email` ne va pas dans le cache Redis du profil.

### Mot de passe oublié

`password_resets` porte au plus un lien par compte : hash du token, expiration après 1 heure. Une nouvelle demande le remplace, l'utilisation le supprime.

1. `POST /api/auth/password/forgot` (si les emails sont activés) reçoit un nom d'utilisateur ou un email et répond `204`. Le lien part à l'email confirmé du compte.
2. La page `/reset-password` lit le token dans le fragment de l'URL.
3. `POST /api/auth/password/reset` change le mot de passe et ouvre une session sur l'appareil. L'adresse du compte est avertie.

Règles à préserver :

- **La réponse part avant la recherche du compte.** Ni elle, ni sa durée ne disent si le compte existe ou a un email. Seule la limite par IP est visible ; celles par compte (5 par heure, 10 par jour) sont muettes et n'annulent pas le lien précédent. L'identifiant saisi ne va pas dans les journaux.
- **Tout se fait dans une transaction**, sous le verrou du compte : consommer le lien, écrire le mot de passe, fermer les accès (`closeAccountAccess`, commun avec `ChangePassword`), ouvrir la session. De deux utilisations simultanées, une seule réussit.
- **Confirmer ou retirer un email, ou changer de mot de passe, annule le lien.**
- **L'email d'un compte créé par un admin est retiré au premier changement de mot de passe** (`users.password_set_by_admin`) : l'admin en connaît le premier mot de passe et a pu y confirmer sa propre adresse, qui lui rendrait l'accès. Les comptes créés ainsi avant la migration 19 ne peuvent pas être reconnus.
- **Aucune route ne crée de lien pour un autre compte.** Seule la commande `reset-link` du binaire le fait, sans SMTP ; la route `reset` existe donc toujours, la route `forgot` seulement avec les emails.
- Le proxy ne relaie pas ces routes au navigateur : la réponse porte une session.

## Frontend — SvelteKit et Svelte 5

Le frontend utilise **Svelte 5 avec les runes** (`$state`, `$derived`, `$effect`), pas la syntaxe réactive de Svelte 4. Styling avec Tailwind CSS.

### Organisation des routes

```
src/routes/
├── (auth)/       Connexion, inscription — layout non authentifié
├── (app)/        Application authentifiée : dashboard, song, setlist, interlude, settings
├── (public)/     Pages accessibles sans compte
├── auth/google/  Départ vers Google et retour
├── auth/passkey/ Connexion et ajout de passkeys
├── api/[...slug] Le proxy vers le backend Go
├── switch-band/  Changement de groupe actif
└── offline/      Page de repli du service worker
```

`(app)/+layout.server.ts` fait office de garde : il redirige vers `/login` si l'utilisateur n'est pas connecté, et vers `/dashboard` s'il n'a pas de groupe actif sélectionné.

### `hooks.server.ts` — le cœur de la session

`src/hooks.server.ts` s'exécute sur chaque requête serveur. Il lit les cookies, **rafraîchit automatiquement le token expiré**, récupère les informations de l'utilisateur et remplit `event.locals` (`user`, `token`, `activeBandId`) — que toutes les routes serveur consomment ensuite.

Un *single-flight* en mémoire évite de créer des sessions en trop quand plusieurs requêtes rafraîchissent en même temps, et le backend tolère en plus un token déjà remplacé pendant 60 secondes. La [section dédiée du README](README.md#-authentification--rafraîchissement-des-tokens) détaille ces règles et leur effet sur une éventuelle mise à l'échelle horizontale.

### Autres dossiers

| Dossier | Contenu |
|---|---|
| `lib/components/` | Composants réutilisables, groupés par domaine (`setlist/`, `song/`, `ui/`) |
| `lib/server/` | Code exécuté uniquement côté serveur (ex. `songActions.ts`) |
| `lib/stores/` | Stores Svelte (ex. `modalStore.ts`) |
| `lib/utils/` | Utilitaires client, dont `pdfGenerator.ts` pour l'export PDF |
| `lib/types.ts` | Types TypeScript partagés |
| `src/service-worker.ts` | Service worker : mode hors-ligne et installation PWA |

## Multi-groupe

Un utilisateur peut appartenir à **plusieurs groupes**. Le groupe courant est mémorisé dans le cookie `active_band_id` et transmis au backend via l'en-tête `X-Band-ID`.

- `/dashboard` liste les groupes de l'utilisateur et permet d'en choisir un.
- `/switch-band` bascule d'un groupe à l'autre.
- Le middleware backend revalide l'appartenance à chaque requête — le cookie n'est jamais une source de confiance à lui seul.

C'est la dimension la plus facile à casser accidentellement : toute nouvelle requête de données doit être filtrée par le groupe issu du contexte. Les tests E2E `make test-cross-band` et `make test-multi-group` existent précisément pour attraper ces régressions.

### Rejoindre un groupe

Personne n'entre dans un groupe sans son accord. Il y a trois façons d'y entrer :

- **Un lien d'invitation** (`band_invitations`, page `/join/[token]`), valable 3 jours et utilisable par plusieurs personnes.
- **Une invitation nominative** (`band_member_invitations`), créée quand un admin invite un compte existant par son nom. Elle n'expire pas, et seul son destinataire peut l'accepter ou la refuser, depuis `/dashboard`. Une invitation inexistante et celle d'un autre compte donnent la même réponse `404`.
- **Un compte créé par un admin** avec un mot de passe temporaire : il est ajouté directement. Seule l'API le permet ; dans l'interface, un nom inconnu renvoie vers le lien d'invitation.

Une invitation en attente ne donne aucun droit, car seule la table `band_users` fait foi. Les opérations qui touchent aux deux tables verrouillent d'abord la ligne du compte (`lockUser`), pour qu'un membre n'ait jamais d'invitation en attente dans son propre groupe, et que le premier groupe rejoint devienne toujours le groupe par défaut.

## Persistance

- **PostgreSQL** — stockage principal, accédé via `pgx/v5` (pool de connexions). Le schéma évolue uniquement par migrations `golang-migrate` dans `backend/db/migrations/`, en paires `.up.sql` / `.down.sql`.
- **Redis** — cache et données à durée de vie courte, via le wrapper `backend/cache/`.

## Tests

| Niveau | Outil | Emplacement |
|---|---|---|
| Unitaires backend | `go test` + mocks de repository | à côté du code testé, dans `backend/` |
| Unitaires frontend | Vitest | `frontend/` |
| End-to-End | Playwright | `frontend/tests/` |

Les tests E2E tournent contre un environnement complet et isolé décrit par `docker-compose.test.yml` (base et Redis dédiés, frontend sur le port 4001), amorcé par `backend/db/seed/`. Voir [CONTRIBUTING.md](CONTRIBUTING.md#lancer-les-tests) pour les commandes.

## Déploiement

- **CI** (`.github/workflows/ci.yml`) — sur chaque PR : scans de sécurité, build, lint, tests unitaires et E2E.
- **CD** (`.github/workflows/cd.yml`) — sur chaque tag de version `vX.Y.Z` : construction et publication des images Docker sur GitHub Container Registry, taguées en semver (`X.Y.Z`, `X.Y`, `latest`), puis déploiement par SSH sur le VPS (migrations, `docker compose up`, vérification de santé).

Un merge sur `main` ne déploie rien : le déploiement est déclenché par la publication d'une version, via `make release-patch|minor|major` (voir [CONTRIBUTING.md](CONTRIBUTING.md#publier-une-version-mainteneurs)). Sur le VPS, le dépôt est positionné sur le tag déployé (`git checkout refs/tags/vX.Y.Z`) avant de jouer les migrations : celles-ci proviennent donc exactement du commit à partir duquel les images ont été construites. Le tag d'image déployé est passé au compose de production via `IMAGE_TAG`, ce qui rend un retour arrière possible en rejouant `cd.yml` (`workflow_dispatch`) sur un tag antérieur.
