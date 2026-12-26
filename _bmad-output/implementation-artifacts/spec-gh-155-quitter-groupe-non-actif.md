---
title: 'Quitter un groupe non actif fait quitter le groupe actif'
type: 'bugfix'
created: '2026-12-26'
status: 'done'
baseline_revision: '92dcc41487332756c61c90b708e984dd021a612a'
review_loop_iteration: 0
followup_review_recommended: false
context: ['{project-root}/CLAUDE.md']
warnings: ['Branche partie de celle de #149 (PR 156).']
deferred: []
---

## Intent

**Problem:** `DELETE /api/bands/{bandId}/members/me` ignorait `{bandId}` et utilisait `X-Band-ID`, toujours égal au groupe actif : on quittait le mauvais groupe.

**Approach:** Cette route utilise le groupe de l'URL. Sur les autres routes `/api/bands/{bandId}/…`, `JWTAuth` refuse (400) une URL qui désigne un autre groupe que `X-Band-ID`.

## Auto Run Result

Corrigé directement par l'agent principal, sans relecture indépendante. Tests unitaires pour chaque critère, vérifiés en échec sans la correction. Scénario Playwright avec deux groupes, exécuté par la CI de la PR.
