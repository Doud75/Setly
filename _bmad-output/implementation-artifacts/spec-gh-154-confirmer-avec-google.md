---
title: 'Confirmer avec Google avant une action sensible sur un compte sans mot de passe'
type: 'feature'
created: '2026-12-26'
status: 'done'
baseline_revision: '7eba8b4'
context: ['{project-root}/CLAUDE.md']
---

## Intent

**Problème :** un compte créé avec Google n'a pas de mot de passe. Une session volée suffit pour lui en donner un, et en chasser le titulaire.

**Choix de l'utilisateur (#154, option A) :** repasser par Google avec le compte déjà lié, sans exiger une authentification récente (`auth_time` n'est pas disponible).

## Règles

- La confirmation réutilise le flux Google (`state`, `nonce`, PKCE) avec un mode dédié. Elle vaut 10 minutes, une seule fois, pour un compte et une action. Le token reste dans un cookie `httpOnly`.
- L'identité reçue doit être celle déjà liée au compte connecté.
- Elle est exigée pour trois actions, si le compte n'a pas de mot de passe : définir un mot de passe, ajouter une passkey, ajouter ou changer l'email de récupération. Les deux dernières donneraient sinon un accès durable.
- **Un compte sans mot de passe ne peut plus délier Google**, même avec une passkey. Sinon : ajouter sa passkey, délier le Google du titulaire, lier le sien, puis confirmer avec. Remplace la règle de #131, jamais publiée.
- Un compte qui a un mot de passe n'est pas concerné.
- Redis ou Google indisponible : refus.

## Limites acceptées

- Ne protège pas si l'intrus utilise l'appareil du membre, où Google est déjà connecté.
- Google désactivé : un compte sans mot de passe ne peut plus faire ces actions.
- Annuler la création d'une passkey consomme la confirmation.

## Critères d'acceptation

Ceux de l'issue, étendus aux trois actions.

## Résultat

- Routes : `POST /api/user/identities/google/confirm/start` et `POST /api/user/identities/google/confirm` (66 au total). Aucune migration.
- `UpdatePassword` vérifie le mot de passe actuel, valide le nouveau, puis consomme la confirmation : un nouveau mot de passe refusé ne la consomme pas. Un premier essai validait le nouveau d'abord ; la CI a montré que cela changeait l'erreur des comptes avec mot de passe.
- Vérifié : tests Go, 475 tests Vitest, svelte-check, ESLint sur les fichiers touchés. Non vérifié : un vrai compte Google, le rendu dans un navigateur.
