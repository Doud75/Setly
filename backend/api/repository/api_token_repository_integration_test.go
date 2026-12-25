package repository_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"setlist/api/model"
	"setlist/api/repository"
)

func seedUser(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var userID int
	username := fmt.Sprintf("pat-%d", time.Now().UnixNano())
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (username, password_hash) VALUES ($1, 'x') RETURNING id`, username).Scan(&userID); err != nil {
		t.Fatalf("création de l'utilisateur: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID); err != nil {
			t.Errorf("nettoyage de l'utilisateur %d: %v", userID, err)
		}
	})
	return userID
}

func TestAPITokenRepository(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := repository.PgAPITokenRepository{DB: pool}
	owner, other := seedUser(t, pool), seedUser(t, pool)

	create := func(name string, expiresAt *time.Time) model.APIToken {
		t.Helper()
		token := model.APIToken{
			UserID:    owner,
			Name:      name,
			TokenHash: fmt.Sprintf("%s-%d", name, time.Now().UnixNano()),
			Prefix:    "setly_abcdef",
			Scopes:    []string{"songs:read", "setlists:write"},
			ExpiresAt: expiresAt,
		}
		if err := repo.Create(ctx, &token); err != nil {
			t.Fatalf("création de %s: %v", name, err)
		}
		return token
	}

	past := time.Now().Add(-time.Hour)
	expired := create("expired", &past)
	active := create("active", nil)
	revoked := create("revoked", nil)

	if err := repo.Revoke(ctx, other, active.ID); !errors.Is(err, repository.ErrAPITokenNotFound) {
		t.Errorf("révocation par un autre compte: %v", err)
	}
	if err := repo.Revoke(ctx, owner, revoked.ID); err != nil {
		t.Fatalf("révocation: %v", err)
	}
	if err := repo.Revoke(ctx, owner, revoked.ID); !errors.Is(err, repository.ErrAPITokenNotFound) {
		t.Errorf("double révocation: %v", err)
	}

	tokens, err := repo.ListActiveByUserID(ctx, owner)
	if err != nil {
		t.Fatalf("liste: %v", err)
	}
	if len(tokens) != 2 || tokens[0].ID != active.ID || tokens[1].ID != expired.ID {
		t.Errorf("liste inattendue: %+v", tokens)
	}
	if tokens, err := repo.ListActiveByUserID(ctx, other); err != nil || tokens == nil || len(tokens) != 0 {
		t.Errorf("liste d'un autre compte: %v, %v", tokens, err)
	}

	found, err := repo.FindByHash(ctx, active.TokenHash)
	if err != nil {
		t.Fatalf("lecture par hash: %v", err)
	}
	if found.ID != active.ID || found.UserID != owner || !slices.Equal(found.Scopes, active.Scopes) ||
		found.ExpiresAt != nil || found.LastUsedAt != nil || found.RevokedAt != nil {
		t.Errorf("token relu inattendu: %+v", found)
	}
	if found, err := repo.FindByHash(ctx, revoked.TokenHash); err != nil || found.RevokedAt == nil {
		t.Errorf("token révoqué: %+v, %v", found, err)
	}
	if _, err := repo.FindByHash(ctx, "inconnu"); !errors.Is(err, repository.ErrAPITokenNotFound) {
		t.Errorf("hash inconnu: %v", err)
	}

	lastUsed := func() time.Time {
		t.Helper()
		if err := repo.TouchLastUsed(ctx, active.ID); err != nil {
			t.Fatalf("mise à jour de last_used_at: %v", err)
		}
		found, err := repo.FindByHash(ctx, active.TokenHash)
		if err != nil || found.LastUsedAt == nil {
			t.Fatalf("last_used_at non renseigné: %v", err)
		}
		return *found.LastUsedAt
	}
	first := lastUsed()
	if second := lastUsed(); !second.Equal(first) {
		t.Error("last_used_at mis à jour deux fois en moins d'une minute")
	}
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET last_used_at = NOW() - INTERVAL '2 minutes' WHERE id = $1`, active.ID); err != nil {
		t.Fatal(err)
	}
	if third := lastUsed(); time.Since(third) > time.Minute {
		t.Errorf("last_used_at non rafraîchi après une minute: %v", third)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, owner); err != nil {
		t.Fatalf("suppression du compte: %v", err)
	}
	if _, err := repo.FindByHash(ctx, active.TokenHash); !errors.Is(err, repository.ErrAPITokenNotFound) {
		t.Errorf("le token survit à son compte: %v", err)
	}
}

func TestUpdatePasswordRevokesAPITokens(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	tokenRepo := repository.PgAPITokenRepository{DB: pool}
	userRepo := repository.PgUserRepository{DB: pool}
	owner, other := seedUser(t, pool), seedUser(t, pool)

	create := func(userID int) model.APIToken {
		t.Helper()
		token := model.APIToken{
			UserID:    userID,
			Name:      "script",
			TokenHash: fmt.Sprintf("password-%d-%d", userID, time.Now().UnixNano()),
			Prefix:    "setly_abcdef",
			Scopes:    []string{"songs:read"},
		}
		if err := tokenRepo.Create(ctx, &token); err != nil {
			t.Fatalf("création du token: %v", err)
		}
		return token
	}
	ownerToken, otherToken := create(owner), create(other)

	if err := userRepo.UpdatePassword(ctx, owner, "nouveau"); err != nil {
		t.Fatalf("changement de mot de passe: %v", err)
	}

	user, err := userRepo.FindUserByID(ctx, owner)
	if err != nil || user.PasswordHash != "nouveau" {
		t.Errorf("mot de passe non modifié: %v", err)
	}
	if found, err := tokenRepo.FindByHash(ctx, ownerToken.TokenHash); err != nil || found.RevokedAt == nil {
		t.Errorf("le token du compte n'est pas révoqué: %v", err)
	}
	if found, err := tokenRepo.FindByHash(ctx, otherToken.TokenHash); err != nil || found.RevokedAt != nil {
		t.Errorf("le token d'un autre compte est touché: %v", err)
	}
}
