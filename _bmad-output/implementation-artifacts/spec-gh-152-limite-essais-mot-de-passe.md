---
title: 'Limiter les essais du mot de passe actuel lors de son changement'
type: 'feature'
created: '2026-12-26'
status: 'done'
baseline_revision: '9d0068d864aa2a13fa5da2e8615339b35896e06b'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md']
warnings: ['Branche partie de celle de #147 (PR 157), qui partage confirmPassword.']
deferred: []
---

## Intent

**Problem:** `PUT /api/user/password` ne limitait pas les essais du mot de passe actuel. Une session volée permettait de le chercher sans fin.

**Approach:** Utiliser `confirmPassword`, avec le compteur partagé avec Google et l'email : 5 échecs par compte et par 15 minutes, puis `429`. Il échoue si Redis ne répond pas.

## Auto Run Result

Codé directement par l'agent principal, sans relecture indépendante. Tests unitaires pour chaque critère de l'issue, y compris le câblage de Redis ; ils échouent sans la limite.
