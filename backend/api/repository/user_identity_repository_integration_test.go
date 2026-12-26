package repository_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"setlist/api/model"
	"setlist/api/repository"
)

func external(provider, subject string) model.ExternalIdentity {
	return model.ExternalIdentity{Provider: provider, ProviderUserID: subject, Email: subject + "@exemple.test"}
}

func cleanupUsername(t *testing.T, pool *pgxpool.Pool, username string) {
	t.Helper()
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM users WHERE username = $1`, username); err != nil {
			t.Errorf("nettoyage de %s: %v", username, err)
		}
	})
}

func countUsers(t *testing.T, pool *pgxpool.Pool, usernames ...string) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM users WHERE username = ANY($1)`, usernames).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestUserIdentityRepository(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgUserIdentityRepository{DB: pool}
	users := &repository.PgUserRepository{DB: pool}
	owner, prefix := seedUser(t, pool)
	other, _ := seedUser(t, pool)
	subject := prefix + "-sub"

	if _, err := repo.FindUserID(ctx, "google", subject); !errors.Is(err, repository.ErrIdentityNotFound) {
		t.Errorf("identité inconnue: %v", err)
	}
	if err := repo.Link(ctx, owner, external("google", subject), time.Now()); err != nil {
		t.Fatalf("liaison: %v", err)
	}
	if found, err := repo.FindUserID(ctx, "google", subject); err != nil || found != owner {
		t.Errorf("compte trouvé = %d, %v", found, err)
	}
	if err := repo.Link(ctx, other, external("google", subject), time.Now()); !errors.Is(err, repository.ErrIdentityTaken) {
		t.Errorf("identité d'un autre compte: %v", err)
	}
	if err := repo.Link(ctx, owner, external("google", subject+"-2"), time.Now()); !errors.Is(err, repository.ErrProviderAlreadyLinked) {
		t.Errorf("seconde identité: %v", err)
	}
	if list, err := repo.ListByUserID(ctx, owner); err != nil || len(list) != 1 || list[0].Provider != "google" ||
		list[0].Email == nil || *list[0].Email != subject+"@exemple.test" || list[0].CreatedAt.IsZero() {
		t.Errorf("liste = %+v, %v", list, err)
	}

	// Le compte a un mot de passe : la déliaison est permise.
	if err := repo.Unlink(ctx, owner, "google", false); err != nil {
		t.Errorf("déliaison: %v", err)
	}
	if err := repo.Unlink(ctx, owner, "google", false); !errors.Is(err, repository.ErrIdentityNotFound) {
		t.Errorf("double déliaison: %v", err)
	}
	if list, err := repo.ListByUserID(ctx, owner); err != nil || list == nil || len(list) != 0 {
		t.Errorf("liste vide = %+v, %v", list, err)
	}

	if _, err := users.ChangePassword(ctx, model.PasswordChange{UserID: owner, NewHash: "autre"}); !errors.Is(err, repository.ErrPasswordChanged) {
		t.Errorf("mot de passe existant remplacé: %v", err)
	}
}

func TestUserIdentityRepository_AccountWithoutPassword(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgUserIdentityRepository{DB: pool}
	users := &repository.PgUserRepository{DB: pool}
	_, prefix := seedUser(t, pool)
	username := prefix + "-g"
	cleanupUsername(t, pool, username)

	user, err := repo.CreateUserWithIdentity(ctx, username, external("google", prefix))
	if err != nil {
		t.Fatalf("création: %v", err)
	}
	if _, err := repo.CreateUserWithIdentity(ctx, username, external("google", prefix+"-x")); !errors.Is(err, repository.ErrDuplicateUsername) {
		t.Errorf("nom pris: %v", err)
	}
	for name, find := range map[string]func() (bool, error){
		"par id":  func() (bool, error) { u, err := users.FindUserByID(ctx, user.ID); return u.HasPassword(), err },
		"par nom": func() (bool, error) { u, err := users.FindUserByUsername(ctx, username); return u.HasPassword(), err },
	} {
		if hasPassword, err := find(); err != nil || hasPassword {
			t.Errorf("lecture %s: mot de passe %v, %v", name, hasPassword, err)
		}
	}

	// Refusée même avec des requêtes simultanées et une seconde identité : une seule
	// des deux peut partir.
	if err := repo.Link(ctx, user.ID, model.ExternalIdentity{Provider: "autre", ProviderUserID: prefix}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if list, err := repo.ListByUserID(ctx, user.ID); err != nil || len(list) != 2 || list[0].Email != nil || list[1].Email == nil {
		t.Errorf("email absent ou présent = %+v, %v", list, err)
	}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, provider := range []string{"google", "autre"} {
		wg.Go(func() { errs[i] = repo.Unlink(ctx, user.ID, provider, false) })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), repository.ErrLastLoginMethod) {
		t.Errorf("déliaisons simultanées: %v", errs)
	}
	if list, err := repo.ListByUserID(ctx, user.ID); err != nil || len(list) != 1 {
		t.Errorf("identités restantes = %+v, %v", list, err)
	}

	if _, err := users.ChangePassword(ctx, model.PasswordChange{UserID: user.ID, NewHash: "nouveau"}); err != nil {
		t.Fatalf("premier mot de passe: %v", err)
	}
	if _, err := users.ChangePassword(ctx, model.PasswordChange{UserID: user.ID, NewHash: "encore"}); !errors.Is(err, repository.ErrPasswordChanged) {
		t.Errorf("second appel: %v", err)
	}
}

func TestCreateUserWithIdentityConcurrent(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgUserIdentityRepository{DB: pool}
	_, prefix := seedUser(t, pool)
	usernames := []string{prefix + "-a", prefix + "-b"}

	errs := make([]error, len(usernames))
	var wg sync.WaitGroup
	for i, username := range usernames {
		cleanupUsername(t, pool, username)
		wg.Go(func() { _, errs[i] = repo.CreateUserWithIdentity(ctx, username, external("google", prefix)) })
	}
	wg.Wait()

	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), repository.ErrIdentityTaken) {
		t.Errorf("erreurs = %v", errs)
	}
	if count := countUsers(t, pool, usernames...); count != 1 {
		t.Errorf("%d comptes créés, attendu 1 (aucun orphelin)", count)
	}
}
