# Setly 🎸

[![CI](https://github.com/Doud75/Setly/actions/workflows/ci.yml/badge.svg)](https://github.com/Doud75/Setly/actions/workflows/ci.yml)
[![Licence : MIT](https://img.shields.io/badge/licence-MIT-blue.svg)](LICENSE)
[![PRs bienvenues](https://img.shields.io/badge/PRs-bienvenues-brightgreen.svg)](CONTRIBUTING.md)

Bienvenue sur **Setly** ! Cette application est une *Progressive Web App* conçue pour aider les groupes de musique à créer, gérer et partager leurs setlists.

📖 [Contribuer](CONTRIBUTING.md) · [Architecture](ARCHITECTURE.md) · [Sécurité](SECURITY.md) · [Changelog](CHANGELOG.md)

## ✨ Fonctionnalités

*   **Gestion de Bibliothèque** : Ajoutez et organisez toutes vos chansons et interludes.
*   **Création de Setlists** : Créez des setlists personnalisées par simple glisser-déposer.
*   **Calcul de Durée** : Calcule automatiquement la durée totale de vos concerts.
*   **Mode PWA** : Installez l'application sur votre téléphone pour un accès rapide.
*   **Export PDF** : Générez un PDF propre de vos setlists pour l'impression ou le partage.
*   **Collaboratif** : Partagez l'accès à votre groupe pour que tout le monde soit synchronisé.

## 🛠️ Stack Technique

Ce projet est un monorepo qui combine un backend en Go avec un frontend moderne en SvelteKit.

*   **Frontend** (`/frontend`):
    *   **Framework** : [SvelteKit](https://kit.svelte.dev/) (avec Svelte 5 & Runes)
    *   **Langage** : TypeScript
    *   **Styling** : [Tailwind CSS](https://tailwindcss.com/)
    *   **PWA** : `@vite-pwa/sveltekit`
    *   **Tests** : Vitest (Unitaires) & Playwright (End-to-End)

*   **Backend** (`/backend`):
    *   **Langage** : [Go](https://go.dev/) (API REST native sans framework)
    *   **Base de données** : PostgreSQL
    *   **Authentification** : JWT (JSON Web Tokens), connexion Google (OpenID Connect) et passkeys (WebAuthn) facultatives
    *   **Migrations** : `golang-migrate`

*   **Environnement** :
    *   **Orchestration** : [Docker](https://www.docker.com/) & Docker Compose
    *   **Automatisation** : `Makefile` pour des commandes simplifiées
    *   **Intégration Continue** : GitHub Actions

## 🔐 Authentification & rafraîchissement des tokens

Chaque refresh remplace le `refresh_token` utilisé par un nouveau. Une session dure **180 jours après son dernier renouvellement**, et un utilisateur peut avoir **10 sessions actives** au plus : au-delà, la moins récemment utilisée est supprimée.

Le backend tolère un token déjà remplacé pendant **60 secondes**, ce qui couvre les refresh concurrents, y compris si le frontend tourne un jour sur plusieurs réplicas. Passé ce délai, il répond 401.

Changer de mot de passe ferme **toutes les sessions** du compte et en ouvre une nouvelle pour l'appareil qui fait la demande. Les autres ne peuvent plus rien changer au compte ni aux membres des groupes, et perdent tout accès à l'expiration de leur JWT, en **30 minutes** au plus.

> Le frontend (`frontend/src/hooks.server.ts`) garde en plus un **single-flight en mémoire process** : pour un même `refresh_token`, un seul appel `/auth/refresh` est émis et son résultat est partagé/caché (~60 s) entre toutes les requêtes concurrentes. Il reste utile pour ne pas créer de sessions en trop, car chaque refresh pendant le délai de grâce en ouvre une qui compte dans la limite de 10. Il n'est valable qu'au sein d'**un seul conteneur Node** : avec plusieurs réplicas, l'authentification continuerait de fonctionner, mais avec quelques sessions superflues.

## 🚀 Démarrage Rapide

Le projet est entièrement conteneurisé avec Docker, ce qui simplifie grandement l'installation.

### Prérequis

Avant de commencer, assurez-vous d'avoir installé les outils suivants sur votre machine :

1.  **[Docker](https://docs.docker.com/get-docker/) & [Docker Compose](https://docs.docker.com/compose/install/)** : Pour lancer l'environnement de développement.
2.  **[Make](https://www.gnu.org/software/make/)** : Pour utiliser les commandes simplifiées du `Makefile`. (généralement pré-installé sur Linux/macOS).
3.  **[Go](https://go.dev/doc/install)** (v1.21+) : Uniquement si vous devez gérer les migrations manuellement.
4.  **[Node.js](https://nodejs.org/)** (v22+) : Uniquement si vous souhaitez développer le frontend en dehors de Docker.

### 1. Configuration Initiale

Commencez par cloner le projet et configurer vos variables d'environnement.

```bash
# Clonez le dépôt
git clone https://github.com/Doud75/Setly.git
cd Setly

# Copiez le fichier d'environnement d'exemple
cp .env.example .env
```

> **Important** : Le fichier `.env` contient des secrets (comme `JWT_SECRET`). Il est ignoré par Git et ne doit jamais être partagé.

#### Connexion avec Google (facultatif)

Sans les trois variables `GOOGLE_*`, les boutons sont masqués et tout le reste fonctionne normalement. Pour l'activer :

1.  Dans la [console Google Cloud](https://console.cloud.google.com/), créez un projet, puis configurez l'écran de consentement OAuth. Les scopes utilisés sont `openid`, `profile` et `email` ; l'email n'est affiché qu'au titulaire du compte.
2.  Créez un **ID client OAuth** de type **Application Web**.
3.  Ajoutez l'**URI de redirection autorisé**, à l'identique : `http://localhost:4000/auth/google/callback` en local, `https://<votre-domaine>/auth/google/callback` en production.
4.  Renseignez `.env`, puis relancez `make up` :

```bash
GOOGLE_CLIENT_ID=<id client>
GOOGLE_CLIENT_SECRET=<code secret>
GOOGLE_REDIRECT_URL=http://localhost:4000/auth/google/callback
```

Redis est nécessaire à cette connexion. En production, ces variables vont dans le `.env` du serveur, lu par le backend et le frontend.

> Désactiver Google après coup bloque les comptes qui n'ont pas défini de mot de passe. Ceux qui ont une passkey peuvent encore se connecter, mais plus définir de mot de passe.

#### Envoi d'emails (facultatif)

Les membres peuvent ajouter une adresse email à leur compte, confirmée par un lien. Elle permet de récupérer un compte dont le mot de passe est oublié, avec « Mot de passe oublié ? » sur la page de connexion. Sans configuration complète, l'interface n'en parle pas et tout le reste fonctionne.

```bash
SMTP_HOST=<serveur du service d'envoi>
SMTP_PORT=587
SMTP_USERNAME=<identifiant>
SMTP_PASSWORD=<mot de passe>
SMTP_FROM="Setly <ne-pas-repondre@votre-domaine>"
ORIGIN=https://votre-domaine
```

*   La connexion est toujours chiffrée, avec un certificat valide : TLS direct sur le port 465, STARTTLS obligatoire sur les autres.
*   `ORIGIN` est l'adresse publique du site, celle des liens dans les emails.
*   Redis est nécessaire : il compte les envois et les essais de mot de passe.
*   En production, ces variables vont dans le `.env` du serveur, lu par le backend et le frontend.
*   Une valeur invalide désactive aussi les emails : le backend démarre normalement et l'indique dans une ligne `[email]`. L'interface suit ce que le backend a réellement activé.
*   Au plus 200 emails de confirmation et de réinitialisation partent par heure. Une ligne `[email] limite totale` apparaît dans les journaux quand ce nombre est atteint.

Avant d'activer l'envoi en production, le mainteneur doit :

1.  **Choisir un service d'envoi** compatible SMTP avec authentification, et vérifier où il héberge les données et ses quotas.
2.  **Configurer le DNS du domaine** d'envoi avec les enregistrements donnés par ce service : SPF, DKIM et DMARC. Sans eux, les emails finissent en spam ou sont refusés.
3.  **Mettre à jour la politique de confidentialité** : adresse email facultative, utilisée seulement pour la récupération du compte et les avertissements de sécurité, transmise au service d'envoi, et supprimable depuis « Mon Compte ».

#### Mot de passe oublié d'un compte sans email

Sur le serveur, dans le dossier du `docker-compose.yml`, cette commande crée un lien pour un compte :

```bash
docker compose exec backend ./main reset-link <nom d'utilisateur>
```

⚠️ **Vérifiez d'abord l'identité de la personne**, de vive voix par exemple : ce lien donne accès au compte. Un message venant d'une adresse ou d'un numéro inconnu ne suffit pas. Envoyez le lien à cette personne seulement.

Le lien est valable 1 heure, ne sert qu'une fois et remplace le précédent. La commande fonctionne sans configuration SMTP ; elle demande seulement `ORIGIN`, l'adresse publique du site.

#### Passkeys (facultatif)

Les membres peuvent se connecter avec Face ID, Touch ID, leur empreinte ou le code de leur appareil. Sans les trois variables `WEBAUTHN_*`, l'interface n'en parle pas et tout le reste fonctionne.

```bash
WEBAUTHN_RP_ID=localhost
WEBAUTHN_RP_ORIGINS=http://localhost:4000
WEBAUTHN_RP_NAME=Setly
```

*   `WEBAUTHN_RP_ID` est le domaine seul, sans `https://` ni port : `votre-domaine` en production.
*   `WEBAUTHN_RP_ORIGINS` est l'adresse publique du site, `https://votre-domaine` en production. S'il y en a plusieurs, séparez-les par des virgules. Toutes doivent être sur ce domaine ou un de ses sous-domaines, en HTTPS sauf sur `localhost`.
*   `WEBAUTHN_RP_NAME` est le nom que l'appareil affiche.
*   Redis est nécessaire à cette connexion. En production, ces variables vont dans le `.env` du serveur.
*   Une valeur manquante ou invalide désactive les passkeys : le backend démarre normalement et l'indique dans une ligne `[passkey]`.

> **`WEBAUTHN_RP_ID` est définitif.** Une passkey est liée à ce domaine : le changer rend inutilisables toutes celles déjà créées. Comme pour Google, désactiver les passkeys après coup bloque les comptes qui n'ont pas d'autre moyen de connexion.

### 2. Lancer l'environnement de développement

Grâce au `Makefile`, lancer tous les services est un jeu d'enfant.

```bash
# Construit les images Docker et démarre tous les services (frontend, backend, DB)
make up
```

Une fois la commande terminée :
*   🚀 **Le Frontend** sera accessible sur [http://localhost:4000](http://localhost:4000)
*   ⚙️ **L'API Backend** sera accessible sur [http://localhost:8089](http://localhost:8089)

Les migrations de la base de données sont appliquées automatiquement au démarrage grâce au service `migrator`.

> **Retour arrière de la migration 14.** Il est refusé tant qu'il reste des comptes sans mot de passe. Le schéma et les données ne changent pas, mais `golang-migrate` a déjà noté la version 13 comme « dirty » et bloque toute migration suivante. Pour remettre la version réelle, sans exécuter de SQL :
>
> ```bash
> docker compose run --rm migrator sh -c '/go/bin/migrate -path db/migrations -database "$DATABASE_URL" force 14'
> ```
>
> La migration 18 se comporte de même tant qu'il reste des comptes qui n'ont qu'une passkey : remplacez `14` par `18`. Sinon, son retour arrière supprime toutes les passkeys.

### Commandes `Makefile` utiles

Voici les commandes que vous utiliserez le plus souvent :

*   `make up` : Démarre tous les services en arrière-plan.
*   `make down` : Arrête et supprime tous les conteneurs.
*   `make logs` : Affiche les logs de tous les services en temps réel.
*   `make shell-back` : Ouvre un terminal `sh` dans le conteneur du backend.
*   `make shell-front` : Ouvre un terminal `sh` dans le conteneur du frontend.

Pour voir toutes les commandes, consultez le fichier `Makefile`.

## 🧪 Lancer les Tests

Le projet est équipé d'une suite de tests complète.

### Tests Unitaires (Frontend)

Ces tests vérifient de petites parties isolées du code frontend (fonctions utilitaires, etc.).

```bash
# Lance les tests unitaires une seule fois
make test-unit

# Lance les tests unitaires en mode "watch" pour le développement
make test-unit-watch
```

### Tests End-to-End (Playwright)

Ces tests simulent une interaction utilisateur complète dans un navigateur. Ils nécessitent un environnement de test dédié.

```bash
# Lance toute la suite de tests E2E (crée un environnement de test complet)
make test
```

> Après l'exécution, un rapport de test HTML détaillé est généré dans `frontend/playwright-report/index.html`.

Vous pouvez également lancer des sous-ensembles de tests (ex: `make test-song-list`) pour un débogage plus rapide.

## 🤝 Comment Contribuer

Ce projet est ouvert aux contributions ! Le guide complet — workflow de fork, convention de commits, exécution des tests, migrations, ce que fait la CI sur votre PR — se trouve dans **[CONTRIBUTING.md](CONTRIBUTING.md)**.

En résumé : la branche `main` est protégée, tout passe par une Pull Request depuis un fork, et `make test-all` doit passer avant de l'ouvrir.

Pour comprendre le fonctionnement interne du projet avant de vous lancer, lisez **[ARCHITECTURE.md](ARCHITECTURE.md)**.

En participant, vous acceptez de respecter notre [code de conduite](CODE_OF_CONDUCT.md).

## 🔒 Sécurité

Pour signaler une faille, n'ouvrez pas d'issue publique : suivez la procédure décrite dans [SECURITY.md](SECURITY.md).

## 📄 Licence

Ce projet est distribué sous licence [MIT](LICENSE).
