-- NULL : mot de passe jamais changé depuis l'ajout de cette colonne.
ALTER TABLE users ADD COLUMN password_changed_at TIMESTAMPTZ;
