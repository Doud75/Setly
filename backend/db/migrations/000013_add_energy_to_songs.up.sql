ALTER TABLE songs
    ADD COLUMN energy TEXT
        CONSTRAINT songs_energy_check CHECK (energy IN ('calme', 'modéré', 'intense'));
