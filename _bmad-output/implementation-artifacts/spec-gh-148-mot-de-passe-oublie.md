---
title: 'Mot de passe oublié : lien de réinitialisation par email'
type: 'feature'
created: '2026-12-26'
status: 'done'
baseline_revision: '56baddf'
context: ['{project-root}/CLAUDE.md']
---

## Intent

**Problème :** un membre qui a oublié son mot de passe ne peut pas récupérer son compte.

**Approche :** un lien à usage unique, valable 1 heure, envoyé à l'email confirmé. Pour un compte sans email, le propriétaire du site crée le lien avec une commande sur le serveur.

## Règles

- Demande publique : réponse immédiate et identique, compte connu ou non. La recherche, le compte des envois et l'envoi se font après la réponse. Seule la limite par IP est visible.
- Une nouvelle demande remplace le lien. Un changement de mot de passe, ou d'adresse, l'annule.
- Une transaction, sous le verrou du compte : consommer le lien, écrire le mot de passe, fermer les sessions, révoquer les tokens API, annuler l'email en attente, ouvrir la session de l'appareil.
- Token dans le fragment de l'URL, haché en base, jamais journalisé. La route qui ouvre la session n'est pas joignable par le navigateur.
- La page et la commande marchent sans SMTP. La demande n'existe que si l'envoi est activé.

## Compte créé par un admin

L'admin en connaît le premier mot de passe et a pu y confirmer sa propre adresse. **L'email d'un tel compte est donc retiré à son premier changement de mot de passe**, réinitialisation comprise (`users.password_set_by_admin`). « Mon Compte » l'annonce.

## Limites acceptées

- Un compte créé par un admin avant cette migration ne peut pas être reconnu.
- Un tiers peut faire envoyer des liens au titulaire : 5 par heure et 10 par jour au plus. Une fois la limite atteinte, le titulaire attend aussi.
- Comme pour un changement, Google et les passkeys restent liés ; l'email d'information invite à les vérifier.

## Critères d'acceptation

Ceux de l'issue.
