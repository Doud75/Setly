package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/auth"

	"go.uber.org/mock/gomock"
)

func TestAuthService_RevokeRefreshToken(t *testing.T) {
	ctx := context.Background()
	const refreshToken = "some-refresh-token"

	t.Run("revokes token owned by the user", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockRepo := mocks.NewMockRefreshTokenRepository(ctrl)
		svc := AuthService{RefreshTokenRepo: mockRepo}

		mockRepo.EXPECT().
			FindRefreshToken(ctx, gomock.Any()).
			Return(model.RefreshToken{UserID: 1, ExpiresAt: time.Now().Add(time.Hour)}, nil)
		mockRepo.EXPECT().
			DeleteRefreshToken(ctx, gomock.Any()).
			Return(nil)

		if err := svc.RevokeRefreshToken(ctx, refreshToken, 1); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("refuses to revoke a token owned by another user", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockRepo := mocks.NewMockRefreshTokenRepository(ctrl)
		svc := AuthService{RefreshTokenRepo: mockRepo}

		mockRepo.EXPECT().
			FindRefreshToken(ctx, gomock.Any()).
			Return(model.RefreshToken{UserID: 999, ExpiresAt: time.Now().Add(time.Hour)}, nil)
		// DeleteRefreshToken must never be called; the mock fails the test otherwise.

		err := svc.RevokeRefreshToken(ctx, refreshToken, 1)
		if err == nil {
			t.Fatal("expected an error when token belongs to another user")
		}
	})

	t.Run("propagates lookup error without deleting", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockRepo := mocks.NewMockRefreshTokenRepository(ctrl)
		svc := AuthService{RefreshTokenRepo: mockRepo}

		mockRepo.EXPECT().
			FindRefreshToken(ctx, gomock.Any()).
			Return(model.RefreshToken{}, errors.New("not found"))

		if err := svc.RevokeRefreshToken(ctx, refreshToken, 1); err == nil {
			t.Fatal("expected the lookup error to be propagated")
		}
	})
}

// fakeRefreshTokenRepo reproduit en mémoire les règles du dépôt PostgreSQL pour les
// scénarios à plusieurs refresh. Le vrai SQL est couvert par les tests d'intégration.
type fakeRefreshTokenRepo struct {
	repository.RefreshTokenRepository
	tokens map[string]*fakeStoredToken
	seq    int
	// beforeRotate simule une opération concurrente entre la lecture et la rotation.
	beforeRotate func()
}

type fakeStoredToken struct {
	model.RefreshToken
	lastUsed int
}

func newFakeRefreshTokenRepo() *fakeRefreshTokenRepo {
	return &fakeRefreshTokenRepo{tokens: map[string]*fakeStoredToken{}}
}

func (f *fakeRefreshTokenRepo) FindRefreshToken(_ context.Context, hash string) (model.RefreshToken, error) {
	token, ok := f.tokens[hash]
	if !ok {
		return model.RefreshToken{}, errors.New("not found")
	}
	return token.RefreshToken, nil
}

func (f *fakeRefreshTokenRepo) DeleteRefreshToken(_ context.Context, hash string) error {
	delete(f.tokens, hash)
	return nil
}

func (f *fakeRefreshTokenRepo) CreateUserSession(_ context.Context, userID int, hash string, expiresAt time.Time) error {
	f.seq++
	f.tokens[hash] = &fakeStoredToken{
		RefreshToken: model.RefreshToken{UserID: userID, TokenHash: hash, ExpiresAt: expiresAt},
		lastUsed:     f.seq,
	}

	for {
		active, oldest := 0, ""
		for h, token := range f.tokens {
			if token.UserID != userID || token.ReplacedAt != nil {
				continue
			}
			active++
			if oldest == "" || token.lastUsed < f.tokens[oldest].lastUsed {
				oldest = h
			}
		}
		if active <= auth.MaxUserSessions {
			return nil
		}
		delete(f.tokens, oldest)
	}
}

func (f *fakeRefreshTokenRepo) CreatePasswordSession(ctx context.Context, userID int, _ string, hash string, expiresAt time.Time) error {
	return f.CreateUserSession(ctx, userID, hash, expiresAt)
}

func (f *fakeRefreshTokenRepo) RotateRefreshToken(ctx context.Context, userID int, oldHash string, newHash string, expiresAt time.Time) error {
	if f.beforeRotate != nil {
		f.beforeRotate()
	}
	old, ok := f.tokens[oldHash]
	if !ok {
		return repository.ErrRefreshTokenRevoked
	}
	if old.ReplacedAt == nil {
		now := time.Now()
		old.ReplacedAt = &now
	}
	return f.CreateUserSession(ctx, userID, newHash, expiresAt)
}

func mustHash(t *testing.T, token string) string {
	t.Helper()
	hash, err := auth.HashRefreshToken(token)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	return hash
}

func TestAuthService_RefreshAccessToken(t *testing.T) {
	ctx := context.Background()
	const userID = 1

	setup := func(t *testing.T) (AuthService, *fakeRefreshTokenRepo) {
		userRepo := mocks.NewMockUserRepository(gomock.NewController(t))
		userRepo.EXPECT().FindBandsByUserID(ctx, userID).Return([]model.Band{}, nil).AnyTimes()
		repo := newFakeRefreshTokenRepo()
		return AuthService{UserRepo: userRepo, RefreshTokenRepo: repo, JWTSecret: "testsecret"}, repo
	}
	openSession := func(t *testing.T, repo *fakeRefreshTokenRepo, token string) {
		t.Helper()
		if err := repo.CreateUserSession(ctx, userID, mustHash(t, token), time.Now().Add(auth.RefreshTokenDuration)); err != nil {
			t.Fatalf("create session: %v", err)
		}
	}
	refresh := func(t *testing.T, svc AuthService, token string) string {
		t.Helper()
		resp, err := svc.RefreshAccessToken(ctx, token)
		if err != nil {
			t.Fatalf("refresh of %q: unexpected error: %v", token, err)
		}
		return resp.RefreshToken
	}
	expectRejected := func(t *testing.T, svc AuthService, repo *fakeRefreshTokenRepo, token string) {
		t.Helper()
		if resp, err := svc.RefreshAccessToken(ctx, token); err == nil || resp != nil {
			t.Fatalf("expected refresh to be rejected, got resp=%v err=%v", resp, err)
		}
		if len(repo.tokens) != 0 {
			t.Fatalf("expected the token deleted and no session created, got %d tokens", len(repo.tokens))
		}
	}

	t.Run("rotates an active token with a sliding expiry", func(t *testing.T) {
		svc, repo := setup(t)
		openSession(t, repo, "device")
		repo.tokens[mustHash(t, "device")].ExpiresAt = time.Now().Add(time.Hour)

		before := time.Now()
		resp, err := svc.RefreshAccessToken(ctx, "device")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.Token == "" || resp.RefreshToken == "" || resp.RefreshToken == "device" {
			t.Fatalf("expected a new token pair, got %+v", resp)
		}
		if repo.tokens[mustHash(t, "device")].ReplacedAt == nil {
			t.Error("the consumed token should be marked as replaced")
		}
		successor := repo.tokens[mustHash(t, resp.RefreshToken)]
		if successor == nil {
			t.Fatal("the successor should be stored")
		}
		const duration = 180 * 24 * time.Hour
		if successor.ExpiresAt.Before(before.Add(duration)) || successor.ExpiresAt.After(time.Now().Add(duration)) {
			t.Errorf("expected expiry 180 days from now, got %v", successor.ExpiresAt)
		}
	})

	t.Run("does not evict another device", func(t *testing.T) {
		svc, repo := setup(t)
		openSession(t, repo, "device-b")
		openSession(t, repo, "device-a")

		current := "device-a"
		for i := 0; i < 20; i++ {
			current = refresh(t, svc, current)
		}
		refresh(t, svc, "device-b")
	})

	t.Run("accepts a second use within the grace period without extending it", func(t *testing.T) {
		svc, repo := setup(t)
		openSession(t, repo, "device")
		refresh(t, svc, "device")

		replacedAt := time.Now().Add(-auth.RefreshTokenGracePeriod + 10*time.Second)
		repo.tokens[mustHash(t, "device")].ReplacedAt = &replacedAt
		refresh(t, svc, "device")

		if got := repo.tokens[mustHash(t, "device")].ReplacedAt; !got.Equal(replacedAt) {
			t.Errorf("replaced_at should keep its first value %v, got %v", replacedAt, got)
		}
	})

	t.Run("rejects a token replayed after the grace period", func(t *testing.T) {
		svc, repo := setup(t)
		openSession(t, repo, "device")
		replacedAt := time.Now().Add(-auth.RefreshTokenGracePeriod - time.Second)
		repo.tokens[mustHash(t, "device")].ReplacedAt = &replacedAt

		expectRejected(t, svc, repo, "device")
	})

	t.Run("rejects an expired token", func(t *testing.T) {
		svc, repo := setup(t)
		openSession(t, repo, "device")
		repo.tokens[mustHash(t, "device")].ExpiresAt = time.Now().Add(-time.Second)

		expectRejected(t, svc, repo, "device")
	})

	t.Run("rejects an unknown token", func(t *testing.T) {
		svc, repo := setup(t)
		expectRejected(t, svc, repo, "unknown")
	})

	t.Run("fails when the token is revoked during the refresh", func(t *testing.T) {
		svc, repo := setup(t)
		openSession(t, repo, "device")
		repo.beforeRotate = func() { delete(repo.tokens, mustHash(t, "device")) }

		expectRejected(t, svc, repo, "device")
	})

	t.Run("does not consume the token when loading bands fails", func(t *testing.T) {
		userRepo := mocks.NewMockUserRepository(gomock.NewController(t))
		userRepo.EXPECT().FindBandsByUserID(ctx, userID).Return(nil, errors.New("database error"))
		repo := newFakeRefreshTokenRepo()
		svc := AuthService{UserRepo: userRepo, RefreshTokenRepo: repo, JWTSecret: "testsecret"}
		openSession(t, repo, "device")

		if _, err := svc.RefreshAccessToken(ctx, "device"); err == nil {
			t.Fatal("expected the error to be propagated")
		}
		if repo.tokens[mustHash(t, "device")].ReplacedAt != nil || len(repo.tokens) != 1 {
			t.Error("the token should still be active")
		}
	})
}
