-- Invitations nominatives, distinctes des liens de band_invitations : la personne
-- n'entre dans band_users qu'après avoir accepté.
CREATE TABLE band_member_invitations (
    id         BIGSERIAL   PRIMARY KEY,
    band_id    INT         NOT NULL REFERENCES bands(id) ON DELETE CASCADE,
    user_id    INT         NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    invited_by INT         REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT band_member_invitations_band_user_key UNIQUE (band_id, user_id)
);

CREATE INDEX idx_band_member_invitations_user_id ON band_member_invitations(user_id);
