package repository_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"setlist/api/repository"
	"setlist/auth"
)

func seedUser(t *testing.T, pool *pgxpool.Pool) (int, string) {
	t.Helper()

	var userID int
	username := fmt.Sprintf("refresh-%d", time.Now().UnixNano())
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO users (username, password_hash) VALUES ($1, 'x') RETURNING id`, username).Scan(&userID); err != nil {
		t.Fatalf("création de l'utilisateur: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID); err != nil {
			t.Errorf("nettoyage de l'utilisateur %d: %v", userID, err)
		}
	})
	return userID, username
}

func createSession(t *testing.T, repo *repository.PgRefreshTokenRepository, userID int, hash string) {
	t.Helper()
	if err := repo.CreateUserSession(context.Background(), userID, hash, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("création de la session %s: %v", hash, err)
	}
}

func tokenExists(t *testing.T, repo *repository.PgRefreshTokenRepository, hash string) bool {
	t.Helper()
	_, err := repo.FindRefreshToken(context.Background(), hash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("lecture du token %s: %v", hash, err)
	}
	return err == nil
}

func TestRotateRefreshToken(t *testing.T) {
	pool := newTestPool(t)
	repo := &repository.PgRefreshTokenRepository{DB: pool}
	ctx := context.Background()
	userID, prefix := seedUser(t, pool)
	oldHash, firstHash, secondHash := prefix+"-old", prefix+"-first", prefix+"-second"
	expiresAt := time.Now().Add(auth.RefreshTokenDuration)

	createSession(t, repo, userID, oldHash)
	if err := repo.RotateRefreshToken(ctx, userID, oldHash, firstHash, expiresAt); err != nil {
		t.Fatalf("première rotation: %v", err)
	}

	replaced, err := repo.FindRefreshToken(ctx, oldHash)
	if err != nil {
		t.Fatalf("relecture de l'ancien token: %v", err)
	}
	if replaced.ReplacedAt == nil {
		t.Fatal("l'ancien token devrait être marqué remplacé")
	}

	successor, err := repo.FindRefreshToken(ctx, firstHash)
	if err != nil {
		t.Fatalf("lecture du successeur: %v", err)
	}
	if successor.UserID != userID || successor.ReplacedAt != nil {
		t.Fatalf("successeur inattendu: %+v", successor)
	}
	if diff := successor.ExpiresAt.Sub(expiresAt).Abs(); diff > time.Millisecond {
		t.Fatalf("expiration du successeur: écart de %v", diff)
	}

	if err := repo.RotateRefreshToken(ctx, userID, oldHash, secondHash, expiresAt); err != nil {
		t.Fatalf("seconde rotation: %v", err)
	}
	again, err := repo.FindRefreshToken(ctx, oldHash)
	if err != nil {
		t.Fatalf("relecture de l'ancien token: %v", err)
	}
	if again.ReplacedAt == nil || !again.ReplacedAt.Equal(*replaced.ReplacedAt) {
		t.Fatalf("le délai de grâce a été prolongé: %v puis %v", replaced.ReplacedAt, again.ReplacedAt)
	}
}

func TestRotateRefreshTokenMissing(t *testing.T) {
	pool := newTestPool(t)
	repo := &repository.PgRefreshTokenRepository{DB: pool}
	userID, prefix := seedUser(t, pool)

	err := repo.RotateRefreshToken(context.Background(), userID, prefix+"-missing", prefix+"-new", time.Now().Add(time.Hour))
	if !errors.Is(err, repository.ErrRefreshTokenRevoked) {
		t.Fatalf("erreur attendue %v, obtenue %v", repository.ErrRefreshTokenRevoked, err)
	}
	if tokenExists(t, repo, prefix+"-new") {
		t.Fatal("aucune session ne devrait être créée")
	}
}

func TestUserSessionEviction(t *testing.T) {
	pool := newTestPool(t)
	repo := &repository.PgRefreshTokenRepository{DB: pool}
	ctx := context.Background()
	userID, prefix := seedUser(t, pool)
	hash := func(i int) string { return fmt.Sprintf("%s-%d", prefix, i) }

	for i := 0; i < auth.MaxUserSessions; i++ {
		createSession(t, repo, userID, hash(i))
	}

	// La session 0 est la plus ancienne mais vient d'être renouvelée : 1 doit être évincée.
	rotated := prefix + "-rotated"
	if err := repo.RotateRefreshToken(ctx, userID, hash(0), rotated, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("rotation: %v", err)
	}
	for i := 1; i < auth.MaxUserSessions; i++ {
		if !tokenExists(t, repo, hash(i)) {
			t.Fatalf("la rotation a évincé la session %d", i)
		}
	}

	createSession(t, repo, userID, hash(auth.MaxUserSessions))

	if tokenExists(t, repo, hash(1)) {
		t.Error("la session la moins récemment utilisée devrait être évincée")
	}
	if !tokenExists(t, repo, rotated) {
		t.Error("la session renouvelée devrait être conservée")
	}
	if !tokenExists(t, repo, hash(0)) {
		t.Error("le token remplacé devrait rester utilisable pendant le délai de grâce")
	}
	for i := 2; i <= auth.MaxUserSessions; i++ {
		if !tokenExists(t, repo, hash(i)) {
			t.Errorf("la session %d devrait être conservée", i)
		}
	}
}

func TestCreateUserSessionConcurrent(t *testing.T) {
	pool := newTestPool(t)
	repo := &repository.PgRefreshTokenRepository{DB: pool}
	userID, prefix := seedUser(t, pool)

	// Limite déjà atteinte : sans verrou, les transactions concurrentes évinceraient
	// toutes la même session et la limite serait dépassée.
	for i := 0; i < auth.MaxUserSessions; i++ {
		createSession(t, repo, userID, fmt.Sprintf("%s-initial-%d", prefix, i))
	}

	errs := make([]error, 2*auth.MaxUserSessions)
	start := make(chan struct{})

	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = repo.CreateUserSession(context.Background(), userID, fmt.Sprintf("%s-%d", prefix, i), time.Now().Add(time.Hour))
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("création concurrente %d en échec: %v", i, err)
		}
	}

	var active int
	if err := pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM refresh_tokens WHERE user_id = $1 AND replaced_at IS NULL`, userID).Scan(&active); err != nil {
		t.Fatalf("comptage des sessions: %v", err)
	}
	if active != auth.MaxUserSessions {
		t.Fatalf("attendu %d sessions actives, obtenu %d", auth.MaxUserSessions, active)
	}
}

func TestCleanExpiredTokens(t *testing.T) {
	pool := newTestPool(t)
	repo := &repository.PgRefreshTokenRepository{DB: pool}
	ctx := context.Background()
	userID, prefix := seedUser(t, pool)

	for _, name := range []string{"active", "grace", "replaced", "expired"} {
		createSession(t, repo, userID, prefix+"-"+name)
	}
	for name, assignment := range map[string]string{
		"grace":    `replaced_at = NOW()`,
		"replaced": `replaced_at = NOW() - INTERVAL '2 minutes'`,
		"expired":  `expires_at = NOW() - INTERVAL '1 minute'`,
	} {
		if _, err := pool.Exec(ctx, `UPDATE refresh_tokens SET `+assignment+` WHERE token_hash = $1`, prefix+"-"+name); err != nil {
			t.Fatalf("préparation du token %s: %v", name, err)
		}
	}

	if err := repo.CleanExpiredTokens(ctx); err != nil {
		t.Fatalf("nettoyage: %v", err)
	}

	for name, expected := range map[string]bool{"active": true, "grace": true, "replaced": false, "expired": false} {
		if got := tokenExists(t, repo, prefix+"-"+name); got != expected {
			t.Errorf("token %s: présent=%v, attendu %v", name, got, expected)
		}
	}
}
