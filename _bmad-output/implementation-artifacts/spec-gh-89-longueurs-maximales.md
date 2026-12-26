---
title: 'Valider les longueurs maximales des payloads côté backend'
type: 'feature'
created: '2026-12-26'
status: 'done'
baseline_revision: '7610c19b46d17f27699120a6b646d21db9f10cf2'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md']
warnings: []
deferred: ['Durées et tempos hors de la plage int32, tronqués en silence par ptrInt32']
---

## Intent

**Problem:** Un texte plus long que sa colonne `VARCHAR(n)` provoquait une erreur PostgreSQL, renvoyée en `500`.

**Approach:** Valider dans les services, avant le dépôt, avec `ValidationError` (`400 VALIDATION_FAILED`). Limites des migrations, comptées en caractères : titres et noms de setlist 255, album 255, tonalité 10, intervenant 100, groupe 100. Noms d'utilisateur et de token étaient déjà validés. Les champs obligatoires faits d'espaces sont refusés. Les formulaires limitent la saisie.

## Auto Run Result

Codé directement par l'agent principal, sans relecture indépendante. Tests Go et Vitest, svelte-check, ESLint et build passent. Chaque limite faussée d'une unité, ou comptée en octets, fait échouer un test.
