package repository_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"setlist/api/model"
	"setlist/api/repository"
)

const passkeyLimit = 10

func newPasskey(credentialID string, signCount uint32) model.Passkey {
	return model.Passkey{Name: "iPhone", Credential: model.PasskeyCredential{
		ID: []byte(credentialID), PublicKey: []byte("clé"), SignCount: signCount, Transports: []string{"internal", "hybrid"},
		AAGUID: make([]byte, 16), BackupEligible: true, BackupState: true,
	}}
}

func seedPasskey(t *testing.T, repo *repository.PgUserPasskeyRepository, userID int, credentialID string) int {
	t.Helper()
	passkey, err := repo.Create(context.Background(), userID, newPasskey(credentialID, 0), passkeyLimit, time.Now())
	if err != nil {
		t.Fatalf("création de la passkey: %v", err)
	}
	return passkey.ID
}

func removePassword(t *testing.T, pool *pgxpool.Pool, userID int) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `UPDATE users SET password_hash = NULL WHERE id = $1`, userID); err != nil {
		t.Fatal(err)
	}
}

func countPasskeys(t *testing.T, repo *repository.PgUserPasskeyRepository, userID int) int {
	t.Helper()
	list, err := repo.ListByUserID(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func TestUserPasskeyRepository(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgUserPasskeyRepository{DB: pool}
	owner, prefix := seedUser(t, pool)
	other, _ := seedUser(t, pool)

	if list, err := repo.ListByUserID(ctx, owner); err != nil || list == nil || len(list) != 0 {
		t.Errorf("liste vide = %+v, %v", list, err)
	}
	handle, err := repo.EnsureUserHandle(ctx, owner, []byte("premier"))
	if err != nil || string(handle) != "premier" {
		t.Fatalf("identifiant = %q, %v", handle, err)
	}
	if handle, err = repo.EnsureUserHandle(ctx, owner, []byte("second")); err != nil || string(handle) != "premier" {
		t.Errorf("identifiant modifié = %q, %v", handle, err)
	}
	if _, err := repo.EnsureUserHandle(ctx, -1, []byte("x")); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("compte absent: %v", err)
	}

	created, err := repo.Create(ctx, owner, newPasskey(prefix, 4_000_000_000), passkeyLimit, time.Now())
	if err != nil || created.ID == 0 || created.CreatedAt.IsZero() {
		t.Fatalf("création = %+v, %v", created, err)
	}
	found, err := repo.FindOwner(ctx, []byte(prefix))
	if err != nil || found.UserID != owner || string(found.UserHandle) != "premier" || found.Passkey.ID != created.ID {
		t.Fatalf("propriétaire = %+v, %v", found, err)
	}
	c := found.Passkey.Credential
	if string(c.PublicKey) != "clé" || c.SignCount != 4_000_000_000 || !slices.Equal(c.Transports, []string{"internal", "hybrid"}) ||
		!bytes.Equal(c.AAGUID, make([]byte, 16)) || !c.BackupEligible || !c.BackupState || found.Passkey.LastUsedAt != nil {
		t.Errorf("passkey relue = %+v", found.Passkey)
	}
	if _, err := repo.FindOwner(ctx, []byte(prefix+"-x")); !errors.Is(err, repository.ErrPasskeyNotFound) {
		t.Errorf("passkey inconnue: %v", err)
	}
	for _, userID := range []int{owner, other} {
		if _, err := repo.Create(ctx, userID, newPasskey(prefix, 0), passkeyLimit, time.Now()); !errors.Is(err, repository.ErrPasskeyTaken) {
			t.Errorf("passkey déjà connue, compte %d: %v", userID, err)
		}
	}

	if err := repo.Rename(ctx, other, created.ID, "à moi"); !errors.Is(err, repository.ErrPasskeyNotFound) {
		t.Errorf("renommage par un autre compte: %v", err)
	}
	if err := repo.Rename(ctx, owner, created.ID, "Mac"); err != nil {
		t.Errorf("renommage: %v", err)
	}
	if list, err := repo.ListByUserID(ctx, owner); err != nil || len(list) != 1 || list[0].Name != "Mac" {
		t.Errorf("liste = %+v, %v", list, err)
	}

	if err := repo.Delete(ctx, other, created.ID, true, time.Now()); !errors.Is(err, repository.ErrPasskeyNotFound) {
		t.Errorf("suppression par un autre compte: %v", err)
	}
	// Le compte a un mot de passe : la suppression est permise.
	if err := repo.Delete(ctx, owner, created.ID, false, time.Now()); err != nil {
		t.Errorf("suppression: %v", err)
	}
	if err := repo.Delete(ctx, owner, created.ID, false, time.Now()); !errors.Is(err, repository.ErrPasskeyNotFound) {
		t.Errorf("double suppression: %v", err)
	}
}

func TestUserPasskeyRepository_RecordUse(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgUserPasskeyRepository{DB: pool}
	owner, prefix := seedUser(t, pool)
	id := seedPasskey(t, repo, owner, prefix)

	for _, step := range []struct {
		count uint32
		want  error
	}{{0, nil}, {0, nil}, {5, nil}, {5, repository.ErrPasskeyCounter}, {4, repository.ErrPasskeyCounter}, {0, repository.ErrPasskeyCounter}, {6, nil}} {
		if err := repo.RecordUse(ctx, id, step.count, false); !errors.Is(err, step.want) {
			t.Errorf("compteur %d: %v, attendu %v", step.count, err, step.want)
		}
	}
	list, err := repo.ListByUserID(ctx, owner)
	if err != nil || list[0].Credential.SignCount != 6 || list[0].Credential.BackupState || list[0].LastUsedAt == nil {
		t.Errorf("passkey = %+v, %v", list, err)
	}

	// Deux connexions simultanées avec la même valeur : une seule passe.
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = repo.RecordUse(ctx, id, 7, false) })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), repository.ErrPasskeyCounter) {
		t.Errorf("connexions simultanées: %v", errs)
	}

	if err := repo.Delete(ctx, owner, id, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordUse(ctx, id, 8, false); !errors.Is(err, repository.ErrPasskeyNotFound) {
		t.Errorf("passkey supprimée: %v", err)
	}
}

func TestUserPasskeyRepository_ConcurrentAdds(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgUserPasskeyRepository{DB: pool}
	owner, prefix := seedUser(t, pool)
	other, _ := seedUser(t, pool)
	for i := range passkeyLimit - 1 {
		seedPasskey(t, repo, owner, fmt.Sprintf("%s-%d", prefix, i))
	}

	errs := make([]error, 4)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = repo.Create(ctx, owner, newPasskey(fmt.Sprintf("%s-course-%d", prefix, i), 0), passkeyLimit, time.Now())
		})
	}
	wg.Wait()
	refused := 0
	for _, err := range errs {
		if errors.Is(err, repository.ErrTooManyPasskeys) {
			refused++
		}
	}
	if count := countPasskeys(t, repo, owner); count != passkeyLimit || refused != 3 {
		t.Errorf("%d passkeys, %d refus: %v", count, refused, errs)
	}

	// La même passkey pour deux comptes : un seul l'obtient.
	third, _ := seedUser(t, pool)
	errs = make([]error, 2)
	for i, userID := range []int{other, third} {
		wg.Go(func() {
			_, errs[i] = repo.Create(ctx, userID, newPasskey(prefix+"-même", 0), passkeyLimit, time.Now())
		})
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), repository.ErrPasskeyTaken) {
		t.Errorf("même passkey: %v", errs)
	}

	handles := make([][]byte, 2)
	for i := range handles {
		wg.Go(func() { handles[i], _ = repo.EnsureUserHandle(ctx, other, fmt.Appendf(nil, "candidat-%d", i)) })
	}
	wg.Wait()
	if len(handles[0]) == 0 || !bytes.Equal(handles[0], handles[1]) {
		t.Errorf("identifiants du compte = %q", handles)
	}
}

func TestUserPasskeyRepository_OutdatedSession(t *testing.T) {
	f := newPasswordFixture(t)
	ctx := context.Background()
	repo := &repository.PgUserPasskeyRepository{DB: f.pool}
	owner, prefix := seedUser(t, f.pool)
	before := time.Now()
	id := seedPasskey(t, repo, owner, prefix)
	if _, err := f.users.ChangePassword(ctx, change(owner, prefix, "")); err != nil {
		t.Fatal(err)
	}

	// Changer de mot de passe ne retire pas les passkeys.
	if count := countPasskeys(t, repo, owner); count != 1 {
		t.Errorf("%d passkeys après le changement", count)
	}
	if _, err := repo.Create(ctx, owner, newPasskey(prefix+"-2", 0), passkeyLimit, before); !errors.Is(err, repository.ErrSessionOutdated) {
		t.Errorf("ajout: %v", err)
	}
	if err := repo.Delete(ctx, owner, id, true, before); !errors.Is(err, repository.ErrSessionOutdated) {
		t.Errorf("suppression: %v", err)
	}
	if count := countPasskeys(t, repo, owner); count != 1 {
		t.Errorf("%d passkeys après les refus", count)
	}
}

// Un intrus qui ajoute une passkey pendant le changement de mot de passe : soit l'ajout est
// antérieur, soit il est refusé. Il ne reste jamais en attente.
func TestUserPasskeyRepository_AddDuringPasswordChange(t *testing.T) {
	f := newPasswordFixture(t)
	ctx := context.Background()
	repo := &repository.PgUserPasskeyRepository{DB: f.pool}
	for range passwordRaces {
		owner, prefix := seedUser(t, f.pool)
		issuedAt := time.Now()
		var addErr, changeErr error
		var wg sync.WaitGroup
		wg.Go(func() { _, addErr = repo.Create(ctx, owner, newPasskey(prefix, 0), passkeyLimit, issuedAt) })
		wg.Go(func() { _, changeErr = f.users.ChangePassword(ctx, change(owner, prefix, "")) })
		wg.Wait()
		if changeErr != nil || (addErr != nil && !errors.Is(addErr, repository.ErrSessionOutdated)) {
			t.Fatalf("ajout %v, changement %v", addErr, changeErr)
		}
		if count := countPasskeys(t, repo, owner); (count == 1) != (addErr == nil) {
			t.Errorf("%d passkeys, ajout: %v", count, addErr)
		}
	}
}

func TestLastLoginMethodCountsPasskeys(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	passkeys := &repository.PgUserPasskeyRepository{DB: pool}
	identities := &repository.PgUserIdentityRepository{DB: pool}

	// account crée un compte sans mot de passe, avec Google si demandé.
	account := func(t *testing.T, google bool, passkeyCount int) (userID int, ids []int) {
		t.Helper()
		userID, prefix := seedUser(t, pool)
		removePassword(t, pool, userID)
		if google {
			if err := identities.Link(ctx, userID, external("google", prefix), time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		for i := range passkeyCount {
			ids = append(ids, seedPasskey(t, passkeys, userID, fmt.Sprintf("%s-%d", prefix, i)))
		}
		return userID, ids
	}

	t.Run("dernière passkey", func(t *testing.T) {
		userID, ids := account(t, false, 1)
		if err := passkeys.Delete(ctx, userID, ids[0], true, time.Now()); !errors.Is(err, repository.ErrLastLoginMethod) {
			t.Errorf("suppression: %v", err)
		}
		if countPasskeys(t, passkeys, userID) != 1 {
			t.Error("passkey supprimée malgré le refus")
		}
	})
	t.Run("passkey avec Google", func(t *testing.T) {
		userID, ids := account(t, true, 1)
		if err := passkeys.Delete(ctx, userID, ids[0], false, time.Now()); !errors.Is(err, repository.ErrLastLoginMethod) {
			t.Errorf("Google désactivé: %v", err)
		}
		if err := passkeys.Delete(ctx, userID, ids[0], true, time.Now()); err != nil {
			t.Errorf("Google activé: %v", err)
		}
	})
	t.Run("Google avec une passkey", func(t *testing.T) {
		userID, _ := account(t, true, 1)
		if err := identities.Unlink(ctx, userID, "google", false); !errors.Is(err, repository.ErrLastLoginMethod) {
			t.Errorf("passkeys désactivées: %v", err)
		}
		if err := identities.Unlink(ctx, userID, "google", true); err != nil {
			t.Errorf("passkeys activées: %v", err)
		}
	})

	assertOneRefused := func(t *testing.T, userID int, first, second func() error) {
		t.Helper()
		errs := make([]error, 2)
		var wg sync.WaitGroup
		wg.Go(func() { errs[0] = first() })
		wg.Go(func() { errs[1] = second() })
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), repository.ErrLastLoginMethod) {
			t.Errorf("compte %d, suppressions simultanées: %v", userID, errs)
		}
	}
	t.Run("deux passkeys en même temps", func(t *testing.T) {
		for range passwordRaces {
			userID, ids := account(t, false, 2)
			assertOneRefused(t, userID,
				func() error { return passkeys.Delete(ctx, userID, ids[0], true, time.Now()) },
				func() error { return passkeys.Delete(ctx, userID, ids[1], true, time.Now()) })
		}
	})
	t.Run("Google et la passkey en même temps", func(t *testing.T) {
		for range passwordRaces {
			userID, ids := account(t, true, 1)
			assertOneRefused(t, userID,
				func() error { return passkeys.Delete(ctx, userID, ids[0], true, time.Now()) },
				func() error { return identities.Unlink(ctx, userID, "google", true) })
		}
	})
}
