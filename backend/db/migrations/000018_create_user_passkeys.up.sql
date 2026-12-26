-- Identifiant du compte pour les passkeys (« user handle ») : aléatoire, sans donnée
-- personnelle, créé au premier ajout et jamais modifié ensuite.
ALTER TABLE users ADD COLUMN passkey_user_handle BYTEA;

CREATE TABLE user_passkeys (
    id              BIGSERIAL    PRIMARY KEY,
    user_id         INT          NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_id   BYTEA        NOT NULL,
    public_key      BYTEA        NOT NULL,
    sign_count      BIGINT       NOT NULL DEFAULT 0, -- reste à 0 pour une passkey synchronisée
    transports      TEXT[]       NOT NULL DEFAULT '{}',
    aaguid          BYTEA        NOT NULL,
    backup_eligible BOOLEAN      NOT NULL,
    backup_state    BOOLEAN      NOT NULL,
    name            VARCHAR(100) NOT NULL,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    last_used_at    TIMESTAMPTZ,
    CONSTRAINT user_passkeys_credential_id_key UNIQUE (credential_id)
);
CREATE INDEX idx_user_passkeys_user_id ON user_passkeys (user_id);
