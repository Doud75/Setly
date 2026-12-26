-- Au plus un lien de réinitialisation par compte. Une nouvelle demande le remplace.
CREATE TABLE password_resets (
    user_id    INT         PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_hash VARCHAR(64) NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL
);

-- Vrai tant que le mot de passe est celui choisi par l'admin qui a créé le compte.
ALTER TABLE users ADD COLUMN password_set_by_admin BOOLEAN NOT NULL DEFAULT FALSE;
