# Changelog

Toutes les modifications notables de ce projet sont consignées dans ce fichier.

Le format s'appuie sur [Keep a Changelog](https://keepachangelog.com/fr/1.1.0/),
et le projet suit le [versionnage sémantique](https://semver.org/lang/fr/).

Les catégories utilisées sont : `Ajouté`, `Modifié`, `Déprécié`, `Retiré`, `Corrigé`, `Sécurité`.

> Ce changelog démarre à l'ouverture du projet en open source. L'historique antérieur
> n'a pas été reconstitué : il reste consultable via `git log`.

## [Non publié]

### Ajouté

- Le composant partagé `Kbd` affiche les raccourcis avec ⌘ sur les appareils Apple et Ctrl sur les autres plateformes (#118).

## [0.5.0] - 2026-12-26

### Ajouté

- Connexion par passkey : se connecter avec Face ID, Touch ID ou son empreinte, sans mot de passe. Les passkeys
  s'ajoutent, se renomment et se suppriment depuis « Mon Compte ». Désactivée tant que les variables
  `WEBAUTHN_*` ne sont pas renseignées ([#131](https://github.com/Doud75/Setly/issues/131)).

- Mot de passe oublié : un lien valable 1 heure, envoyé à l'adresse email confirmée du compte, permet d'en choisir un
  nouveau. Pour un compte sans email, la personne qui gère le serveur crée ce lien avec une commande. Changer de mot de
  passe ainsi déconnecte les autres appareils et révoque les tokens d'accès API
  ([#148](https://github.com/Doud75/Setly/issues/148)).

### Sécurité

- L'adresse email d'un compte créé par un admin est retirée au premier changement de mot de passe : l'admin a pu y mettre
  la sienne ([#148](https://github.com/Doud75/Setly/issues/148)).
- Un compte sans mot de passe doit repasser par Google pour définir un mot de passe, ajouter une passkey ou changer
  son adresse email. Pour délier Google, il doit d'abord définir un mot de passe
  ([#154](https://github.com/Doud75/Setly/issues/154)).

## [0.4.0] - 2026-12-26

### Ajouté

- Adresse email facultative : chaque membre peut en ajouter une à l'inscription ou depuis « Mon Compte », et la
  confirme avec un lien valable 24 heures. Elle servira à récupérer un compte dont le mot de passe est oublié.
  Désactivée tant que les variables `SMTP_*` ne sont pas renseignées
  ([#147](https://github.com/Doud75/Setly/issues/147)).
- Connexion avec Google : créer un compte sans mot de passe, se connecter, et lier ou délier Google depuis
  « Mon Compte », en confirmant son mot de passe. Un compte créé avec Google peut ensuite en définir un. Désactivée tant que les
  variables `GOOGLE_*` ne sont pas renseignées
  ([#95](https://github.com/Doud75/Setly/issues/95)).
- Tokens d'accès personnels : depuis « Mon Compte », chaque utilisateur peut créer et révoquer des tokens
  `setly_…` limités par des autorisations, pour utiliser l'API depuis un script ou un assistant.
  Changer de mot de passe les révoque tous
  ([#135](https://github.com/Doud75/Setly/issues/135)).
- Les éléments d'une setlist se réordonnent au clavier depuis leur poignée (Espace ou Entrée pour saisir
  et déposer, flèches pour déplacer, Échap pour annuler), avec des annonces en français pour les lecteurs
  d'écran ([#85](https://github.com/Doud75/Setly/issues/85)).
- Une énergie optionnelle (calme, modéré, intense) sur les chansons, affichée et filtrable dans la
  bibliothèque ([#90](https://github.com/Doud75/Setly/issues/90)).
- Les administrateurs invitent un compte existant par son nom depuis la page des membres, y voient les
  invitations en attente et peuvent les annuler ([#149](https://github.com/Doud75/Setly/issues/149)).
- Les modales s'utilisent au clavier et avec un lecteur d'écran : le focus y entre à l'ouverture, `Tab` y
  reste, Échap les ferme, le focus revient ensuite à l'élément qui les a ouvertes, et leur titre est annoncé.
  Une modale ouverte se ferme quand on change de page
  ([#83](https://github.com/Doud75/Setly/issues/83)).

### Modifié

- Inviter un compte existant par son nom d'utilisateur ne l'ajoute plus directement au groupe : la personne
  accepte ou refuse l'invitation depuis « Mes Groupes »
  ([#149](https://github.com/Doud75/Setly/issues/149)).
- Tous les workflows GitHub Actions s'exécutent sur `ubuntu-24.04`, déploiement compris, au lieu de suivre
  `ubuntu-latest` et ses changements d'OS ([#128](https://github.com/Doud75/Setly/issues/128)).

### Corrigé

- Quitter un groupe depuis « Mes Groupes » quitte bien le groupe choisi, et non le groupe actif
  ([#155](https://github.com/Doud75/Setly/issues/155)).
- Le tableau de bord affiche la liste à jour des groupes après avoir quitté l'un d'eux
  ([#149](https://github.com/Doud75/Setly/issues/149)).
- La connexion, l'inscription et la modification d'une chanson refusent de renvoyer vers un autre site
  après un lien piégé (`redirectTo=//autre-site`) ([#95](https://github.com/Doud75/Setly/issues/95)).
- Utiliser Setly sur un appareil ne déconnecte plus les autres : chaque renouvellement de session remplace
  le token utilisé au lieu d'en ajouter un, jusqu'à 10 appareils peuvent rester connectés, et une session
  dure 180 jours après la dernière utilisation ([#129](https://github.com/Doud75/Setly/issues/129)).
- Un titre, un nom ou une tonalité trop longs affichent un message clair au lieu d'une erreur interne, pour
  les chansons, setlists, interludes et groupes. Les formulaires limitent aussi la saisie, et un titre fait
  seulement d'espaces est refusé ([#89](https://github.com/Doud75/Setly/issues/89)).

### Sécurité

- Changer de mot de passe limite les essais du mot de passe actuel : après 5 erreurs, le compte attend
  15 minutes. Lier ou délier Google et modifier son email utilisent le même compteur
  ([#152](https://github.com/Doud75/Setly/issues/152)).
- Changer de mot de passe déconnecte tous les autres appareils, au lieu de leur laisser leur session jusqu'à
  180 jours. Un appareil déconnecté peut encore utiliser les setlists, chansons et interludes pendant 30 minutes
  au plus, mais ne peut plus rien changer au compte ni aux membres des groupes. « Mon Compte » prévient aussi
  qu'un compte Google lié permet toujours de se connecter ([#144](https://github.com/Doud75/Setly/issues/144)).
- Le backend passe à Go 1.26.12, qui corrige trois vulnérabilités de la bibliothèque standard
  (GO-2026-7049, GO-2026-7051, GO-2026-7052).
- Mise à jour de `dompurify` (3.5.2) pour corriger la vulnérabilité CVE-2026-144292.
- Le scan de sécurité des Pull Requests les bloque quand il trouve une vulnérabilité corrigible, au lieu de
  seulement la signaler.

## [0.3.0] - 2026-11-17

### Ajouté

- Framework [BMAD](https://github.com/bmad-code-org/BMAD-METHOD) (module `bmm`) pour l'assistance au
  développement par agents IA, et un workflow qui transforme une issue étiquetée `agent-ready` en Pull
  Request relue par un humain avant tout merge.

### Modifié

- Le backend passe à Go 1.26.11 (Go 1.25 n'est plus maintenu) : `go.mod`, image Docker et CI.
- La CI épingle la version de `govulncheck` et exécute les tests E2E sur `ubuntu-24.04`, Playwright ne
  prenant pas encore en charge Ubuntu 26.04.

### Sécurité

- Mise à jour de `golang.org/x/crypto` (0.55.0), `golang.org/x/text` (0.41.0), `devalue` (5.9.4) et
  `dompurify` (3.4.18) pour corriger des vulnérabilités signalées par govulncheck et Trivy.

## [0.2.0] - 2026-08-07

### Ajouté

- Cibles `make release-patch`, `make release-minor` et `make release-major` : elles datent la section
  `[Non publié]` de ce fichier, poussent le commit de release sur `main` puis le tag `vX.Y.Z`, ce qui
  déclenche le déploiement. `make release-dry-run` montre le résultat sans rien modifier.

### Modifié

- Le déploiement en production se déclenche désormais sur un tag de version `vX.Y.Z` (ou une exécution
  manuelle du workflow sur un tag) au lieu de chaque push sur `main`. Fusionner une Pull Request ne
  déploie plus ([#101](https://github.com/Doud75/Setly/issues/101)).
- Les images publiées sur GitHub Container Registry portent le tag semver de la version (`X.Y.Z` et
  `X.Y`) en plus de `latest`, et c'est ce tag qui est déployé — un retour arrière consiste à rejouer
  le workflow sur un tag antérieur.

### Corrigé

- Les migrations jouées sur le VPS provenaient de la tête de `main` (`git pull`) et non du commit à
  partir duquel les images avaient été construites : un merge survenant entre le build et le
  déploiement appliquait les migrations d'un autre commit que le code déployé. Le VPS se positionne
  maintenant sur le tag déployé.

## [0.1.0] - 2026-08-06

Première release publique, à l'ouverture du projet en open source.

### Ajouté

- Licence MIT (`LICENSE`).
- Guide de contribution (`CONTRIBUTING.md`) : workflow de fork, convention de commits, exécution des tests, migrations.
- Code de conduite (`CODE_OF_CONDUCT.md`), basé sur le Contributor Covenant 2.1.
- Politique de sécurité (`SECURITY.md`) et procédure de signalement privé des vulnérabilités.
- Vue d'ensemble de l'architecture (`ARCHITECTURE.md`).
- Templates GitHub : formulaires d'issue (bug, fonctionnalité) et template de Pull Request.
- Workflow `security.yml` : `govulncheck` et Trivy en version bloquante, une fois par semaine.
- Cible `make test-backend-integration` : tests backend exécutés contre une vraie base
  PostgreSQL, avec un test de concurrence sur l'ajout d'éléments à une setlist.

### Modifié

- Le job de sécurité de la CI devient informatif sur les Pull Requests, pour ne pas
  faire échouer la contribution d'un tiers à cause d'une CVE dans une dépendance.
- `.github/CODEOWNERS` : ajout du motif de chemin manquant, sans lequel la règle était
  ignorée par GitHub et aucune review n'était demandée automatiquement.
- L'action `trivy-action` est épinglée sur une version au lieu de suivre `master`.
- La CI annule désormais les exécutions rendues obsolètes par un nouveau push.

### Corrigé

- L'ajout d'un morceau à une setlist n'était pas transactionnel : la position était calculée
  puis insérée en deux requêtes distinctes. Deux membres ajoutant un morceau à la même setlist
  au même moment obtenaient la même position, la seconde insertion violait la contrainte
  `unique_position_in_setlist` et l'utilisateur recevait une erreur 500 ([#80](https://github.com/Doud75/Setly/issues/80)).

[Non publié]: https://github.com/Doud75/Setly/compare/v0.5.0...HEAD
[0.5.0]: https://github.com/Doud75/Setly/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/Doud75/Setly/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/Doud75/Setly/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/Doud75/Setly/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/Doud75/Setly/releases/tag/v0.1.0
