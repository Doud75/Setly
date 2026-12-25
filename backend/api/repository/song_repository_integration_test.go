package repository_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"setlist/api/model"
	"setlist/api/repository"
)

func TestSongRepositoryEnergy(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := repository.PgSongRepository{DB: pool}

	var bandID int
	bandName := fmt.Sprintf("energy-%d", time.Now().UnixNano())
	if err := pool.QueryRow(ctx, `INSERT INTO bands (name) VALUES ($1) RETURNING id`, bandName).Scan(&bandID); err != nil {
		t.Fatalf("création du groupe: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM bands WHERE id = $1`, bandID); err != nil {
			t.Errorf("nettoyage du groupe %d: %v", bandID, err)
		}
	})

	energy := func(value string) *string { return &value }
	assertEnergy := func(id int, want *string) {
		t.Helper()
		check := func(source string, got *string) {
			t.Helper()
			if (got == nil) != (want == nil) || (want != nil && *got != *want) {
				t.Errorf("%s: énergie inattendue pour la chanson %d", source, id)
			}
		}

		song, err := repo.GetSongByID(ctx, id, bandID)
		if err != nil {
			t.Fatalf("détail: %v", err)
		}
		check("détail", song.Energy)

		songs, err := repo.GetAllSongsByBandID(ctx, bandID)
		if err != nil {
			t.Fatalf("liste: %v", err)
		}
		for _, listed := range songs {
			if listed.ID == id {
				check("liste", listed.Energy)
				return
			}
		}
		t.Errorf("chanson %d absente de la liste", id)
	}

	song := model.Song{BandID: bandID, Title: "Song", Instrumentation: json.RawMessage("null")}

	untagged, err := repo.CreateSong(ctx, song)
	if err != nil {
		t.Fatalf("création sans énergie: %v", err)
	}
	assertEnergy(untagged.ID, nil)

	for _, value := range []string{"calme", "modéré", "intense"} {
		song.Energy = energy(value)
		created, err := repo.CreateSong(ctx, song)
		if err != nil {
			t.Fatalf("création avec %q: %v", value, err)
		}
		assertEnergy(created.ID, song.Energy)

		created.Energy = nil
		if _, err := repo.UpdateSong(ctx, created); err != nil {
			t.Fatalf("retrait de %q: %v", value, err)
		}
		assertEnergy(created.ID, nil)

		created.Energy = energy(value)
		if _, err := repo.UpdateSong(ctx, created); err != nil {
			t.Fatalf("ajout de %q: %v", value, err)
		}
		assertEnergy(created.ID, created.Energy)
	}

	song.Energy = energy("fort")
	if _, err := repo.CreateSong(ctx, song); err == nil {
		t.Error("la contrainte CHECK aurait dû refuser une énergie inconnue")
	}
}
