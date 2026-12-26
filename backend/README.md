# Backend — API Setly

Ce service est l'API en Go de l'application Setly. Il gère l'authentification des utilisateurs, la gestion des groupes (bands), et toutes les données relatives aux chansons et aux setlists.

## Stack Technique

- **Langage** : Go 1.21+ (sans framework web)
- **Base de données** : PostgreSQL
- **Driver DB** : `pgx/v5` (pool de connexions)
- **Migrations** : `golang-migrate/migrate`
- **Authentification** : JWT (JSON Web Tokens)
- **Containerisation** : Docker

---

## Prérequis

Avant de commencer, assurez-vous d'avoir installé :
- [Go](https://go.dev/doc/install) (version 1.21 ou supérieure)
- [Docker](https://docs.docker.com/get-docker/) et [Docker Compose](https://docs.docker.com/compose/install/)
- L'outil de migration :
  ```bash
  go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest
  ```
  *(Si la commande `migrate` n'est pas trouvée, assurez-vous que `$(go env GOPATH)/bin` est dans votre `$PATH`)*

---

## Démarrage Rapide (avec Docker)

Toutes les commandes sont à lancer depuis la **racine du dépôt**, pas depuis le dossier `backend`.

### 1. Configuration (Première fois uniquement)

Copiez le fichier d'exemple pour les variables d'environnement.
```bash
cp .env.example .env
```
Personnalisez les valeurs dans `.env` si nécessaire (surtout `JWT_SECRET`).

### 2. Lancer la Base de Données et les Migrations (Première fois uniquement)

```bash
# 1. Démarre uniquement le conteneur de la base de données
make db-up

# 2. Applique les schémas de table à la base de données
make migrate
```

### 3. Lancer le Projet Complet

Pour démarrer tous les services (backend, frontend, db) :
```bash
make up
```
L'API sera accessible à l'adresse `http://localhost:8089`.

---

## Commandes Utiles (`Makefile`)

- `make up`: Démarre tous les services en mode détaché.
- `make down`: Arrête et supprime tous les conteneurs.
- `make logs`: Affiche les logs de tous les services en temps réel.
- `make shell-back`: Ouvre un terminal `sh` à l'intérieur du conteneur du backend.

## Gestion de la Base de Données

- **Créer une nouvelle migration** : `make migrate-create name=le_nom_de_la_migration`
- **Appliquer les migrations** : `make migrate`
- **Se connecter à la base de données** : `make db-connect`

---

## Endpoints de l'API

L'API expose 68 routes, toutes préfixées par `/api/`. La référence à jour, avec les payloads
et les en-têtes attendus, est la **collection Postman** du dépôt :

- [`backend/postman/setly.postman_collection.json`](postman/setly.postman_collection.json) — à importer dans Postman
- [`backend/postman/README.md`](postman/README.md) — comment s'en servir

En deux mots :

| Domaine | Routes | Auth |
| --- | --- | --- |
| Auth | `POST /api/auth/{signup,login,refresh,logout}` | publique |
| Google (si configuré) | `POST /api/auth/google/{start,callback,complete-signup}` | publique |
| Moyens de connexion | `GET /api/user/identities`, et si Google est configuré `POST .../google/start`, `POST .../google/confirm/start`, `POST .../google/confirm`, `POST` et `DELETE .../google` | JWT seul |
| Connexion par passkey (si configurée) | `POST /api/auth/passkey/{begin,finish}` | publique |
| Passkeys du compte (si configurées) | `GET /api/user/passkeys`, `POST /api/user/passkeys/register/{begin,finish}`, `PATCH` et `DELETE /api/user/passkeys/{id}` | JWT seul |
| Email (si configuré) | `GET`, `PUT` et `DELETE /api/user/email`, `POST /api/user/email/resend` | JWT seul |
| Confirmation de l'email (si configuré) | `POST /api/auth/email/confirm` | publique |
| Mot de passe oublié | `POST /api/auth/password/forgot` (si l'email est configuré), `POST /api/auth/password/reset` | publique |
| Utilisateur | `GET /api/user/{info,bands}`, `PUT /api/user/{password,default-band}` | JWT, ou PAT `bands:read` pour les `GET` |
| Tokens d'accès | `GET` et `POST /api/user/api-tokens`, `DELETE /api/user/api-tokens/{id}` | JWT seul |
| Groupes | `POST /api/bands`, `GET` et `POST /api/bands/{bandId}/members`, `PUT .../role`, `DELETE .../{userId}`, `DELETE .../me` | JWT + `X-Band-ID`, ou PAT `bands:read` + `X-Band-ID` pour lister les membres |
| Invitations | `POST /api/bands/{bandId}/invitations`, `GET /api/invitations/{token}`, `POST .../accept` | mixte |
| Invitations nominatives | `GET /api/user/invitations`, `POST .../{id}/accept`, `DELETE .../{id}`, et pour les admins `GET /api/bands/{bandId}/member-invitations`, `DELETE .../{id}` | JWT seul, + `X-Band-ID` pour les admins |
| Chansons | `GET` et `POST /api/song`, `GET`, `PUT`, `DELETE /api/song/{id}` | JWT ou PAT `songs:*` + `X-Band-ID` |
| Setlists | `GET` et `POST /api/setlist`, `GET`, `PUT`, `DELETE /api/setlist/{id}`, `POST .../duplicate`, `POST .../items`, `PUT .../items/order`, `PUT`, `DELETE /api/setlist/item/{itemId}` | JWT ou PAT `setlists:*` + `X-Band-ID` |
| Interludes | `GET` et `POST /api/interlude`, `PUT /api/interlude/{id}` | JWT ou PAT `interludes:*` + `X-Band-ID` |
| Système | `GET /api/health`, `GET /api/features` | publique |

`PUT /api/user/password` ferme toutes les sessions du compte. Avec un `refresh_token` valide dans le corps, sa
réponse contient la nouvelle session de l'appareil (`session`), sinon `session` vaut `null` et il faut se
reconnecter. Les routes de compte et de groupe fermées aux PAT (`middleware.DenyPAT`) refusent
ensuite les JWT émis avant le changement (`401`, code `SESSION_OUTDATED`).

Trois règles transverses :

- L'en-tête `Authorization` porte soit un JWT de session, soit un token d'accès personnel (PAT) :
  `Bearer setly_…`. Un PAT est limité par ses scopes (`songs:read`, `songs:write`…, l'écriture impliquant la
  lecture du même domaine) ; sans le scope requis, ou sur une route « JWT seul », l'API répond `403` avec le
  code `INSUFFICIENT_SCOPE`.
- Les routes du groupe actif exigent l'en-tête **`X-Band-ID`** en plus du `Authorization` ;
  sans lui l'API répond `400 En-tête X-Band-ID manquant.`
- Dans `/api/bands/{bandId}/…`, `{bandId}` doit être identique à `X-Band-ID`, sinon l'API répond `400`.
  Seule exception : `DELETE .../members/me`, qui quitte le groupe de l'URL quel que soit le groupe actif ;
- Les suppressions et la gestion des membres passent par `middleware.AdminOnly` : `403` pour un simple membre.

Les erreurs suivent toutes le format de `api/apierror` :
`{ "error": { "code": "...", "message": "..." } }`.
