-- Sans la colonne, un token déjà remplacé redeviendrait valide : on le supprime d'abord.
DELETE FROM refresh_tokens WHERE replaced_at IS NOT NULL;
ALTER TABLE refresh_tokens DROP COLUMN IF EXISTS replaced_at;
