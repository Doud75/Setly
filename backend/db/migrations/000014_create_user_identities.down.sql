-- Sans mot de passe ni identité, ces comptes seraient définitivement inaccessibles :
-- on refuse avant toute modification. Le fichier s'exécute en une seule transaction implicite.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM users WHERE password_hash IS NULL) THEN
        RAISE EXCEPTION 'Retour arrière impossible : des comptes n''ont pas de mot de passe.';
    END IF;
END $$;

ALTER TABLE users ALTER COLUMN password_hash SET NOT NULL;
DROP TABLE user_identities;
