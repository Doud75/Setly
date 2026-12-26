-- Une passkey peut être le seul moyen de connexion d'un compte : on refuse avant toute
-- modification plutôt que de le rendre définitivement inaccessible. Le fichier s'exécute en
-- une seule transaction implicite.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM users u
        WHERE u.password_hash IS NULL
          AND NOT EXISTS (SELECT 1 FROM user_identities i WHERE i.user_id = u.id)
          AND EXISTS (SELECT 1 FROM user_passkeys p WHERE p.user_id = u.id)
    ) THEN
        RAISE EXCEPTION 'Retour arrière impossible : des comptes n''ont qu''une passkey pour se connecter.';
    END IF;
END $$;

DROP TABLE user_passkeys;
ALTER TABLE users DROP COLUMN passkey_user_handle;
