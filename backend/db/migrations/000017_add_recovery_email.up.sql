-- Email de récupération, toujours confirmé. NULL : aucun.
ALTER TABLE users ADD COLUMN email TEXT;
CREATE UNIQUE INDEX users_email_key ON users (LOWER(email));

-- Au plus une demande en attente par compte. Elle ne réserve pas l'adresse.
CREATE TABLE email_confirmations (
    user_id    INT         PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    email      TEXT        NOT NULL,
    token_hash VARCHAR(64) NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL
);
