CREATE TABLE user_identities (
    id               BIGSERIAL    PRIMARY KEY,
    user_id          INT          NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider         VARCHAR(20)  NOT NULL,
    provider_user_id VARCHAR(255) NOT NULL,
    email            TEXT, -- informatif : ne sert jamais à reconnaître un compte
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT user_identities_provider_identity_key UNIQUE (provider, provider_user_id),
    CONSTRAINT user_identities_user_provider_key UNIQUE (user_id, provider)
);

-- NULL : compte créé avec un fournisseur externe, sans mot de passe.
ALTER TABLE users ALTER COLUMN password_hash DROP NOT NULL;
