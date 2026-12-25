package repository_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"setlist/api/model"
	"setlist/api/repository"
)

// Nombre de courses lancées par test : l'ordre des deux transactions varie.
const passwordRaces = 20

type passwordFixture struct {
	pool     *pgxpool.Pool
	users    *repository.PgUserRepository
	sessions *repository.PgRefreshTokenRepository
	tokens   *repository.PgAPITokenRepository
}

func newPasswordFixture(t *testing.T) passwordFixture {
	pool := newTestPool(t)
	return passwordFixture{
		pool:     pool,
		users:    &repository.PgUserRepository{DB: pool},
		sessions: &repository.PgRefreshTokenRepository{DB: pool},
		tokens:   &repository.PgAPITokenRepository{DB: pool},
	}
}

// change part du hash 'x' posé par seedUser et présente le refresh token donné.
func change(userID int, prefix, presented string) model.PasswordChange {
	return model.PasswordChange{
		UserID:             userID,
		CurrentHash:        "x",
		NewHash:            "nouveau",
		PresentedTokenHash: presented,
		SessionTokenHash:   prefix + "-new",
		SessionExpiresAt:   time.Now().Add(time.Hour),
	}
}

func (f passwordFixture) sessionHashes(t *testing.T, userID int) []string {
	t.Helper()
	hashes, err := f.sessions.GetUserTokenHashes(context.Background(), userID)
	if err != nil {
		t.Fatalf("lecture des sessions: %v", err)
	}
	slices.Sort(hashes)
	return hashes
}

func (f passwordFixture) createAPIToken(userID int, hash string, sessionIssuedAt time.Time) error {
	return f.tokens.Create(context.Background(), &model.APIToken{
		UserID: userID, Name: "script", TokenHash: hash, Prefix: "setly_abcdef", Scopes: []string{"songs:read"},
	}, sessionIssuedAt)
}

func (f passwordFixture) activeAPITokens(t *testing.T, userID int) int {
	t.Helper()
	tokens, err := f.tokens.ListActiveByUserID(context.Background(), userID)
	if err != nil {
		t.Fatalf("lecture des tokens d'accès: %v", err)
	}
	return len(tokens)
}

func (f passwordFixture) passwordHash(t *testing.T, userID int) string {
	t.Helper()
	user, err := f.users.FindUserByID(context.Background(), userID)
	if err != nil {
		t.Fatalf("lecture du compte: %v", err)
	}
	return user.PasswordHash
}

func TestChangePasswordClosesSessions(t *testing.T) {
	f := newPasswordFixture(t)
	ctx := context.Background()
	other, otherPrefix := seedUser(t, f.pool)
	createSession(t, f.sessions, other, otherPrefix)
	if err := f.createAPIToken(other, otherPrefix, time.Now()); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		// presented vaut "device" pour le token de l'appareil.
		presented string
		update    string
		opened    bool
	}{
		{"token actif", "device", "", true},
		{"token remplacé, délai de grâce", "device", `replaced_at = NOW()`, true},
		{"token remplacé depuis trop longtemps", "device", `replaced_at = NOW() - INTERVAL '2 minutes'`, false},
		{"token expiré", "device", `expires_at = NOW() - INTERVAL '1 minute'`, false},
		{"token absent", "", "", false},
		{"token inconnu", "inconnu", "", false},
		{"token d'un autre compte", otherPrefix, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			userID, prefix := seedUser(t, f.pool)
			device := prefix + "-device"
			for _, hash := range []string{device, prefix + "-b", prefix + "-replaced"} {
				createSession(t, f.sessions, userID, hash)
			}
			if _, err := f.pool.Exec(ctx, `UPDATE refresh_tokens SET replaced_at = NOW() WHERE token_hash = $1`, prefix+"-replaced"); err != nil {
				t.Fatal(err)
			}
			if tt.update != "" {
				if _, err := f.pool.Exec(ctx, `UPDATE refresh_tokens SET `+tt.update+` WHERE token_hash = $1`, device); err != nil {
					t.Fatal(err)
				}
			}
			presented := tt.presented
			if presented == "device" {
				presented = device
			}

			opened, err := f.users.ChangePassword(ctx, change(userID, prefix, presented))
			if err != nil || opened != tt.opened {
				t.Fatalf("session ouverte = %v, erreur = %v, attendu %v", opened, err, tt.opened)
			}
			var want []string
			if tt.opened {
				want = []string{prefix + "-new"}
			}
			if got := f.sessionHashes(t, userID); !slices.Equal(got, want) {
				t.Errorf("sessions = %v, attendu %v", got, want)
			}
			if got := f.passwordHash(t, userID); got != "nouveau" {
				t.Errorf("mot de passe = %q", got)
			}
			// Les anciens refresh tokens sont refusés, même pendant le délai de grâce.
			for _, hash := range []string{device, prefix + "-b"} {
				if err := f.sessions.RotateRefreshToken(ctx, userID, hash, hash+"-next", time.Now().Add(time.Hour)); !errors.Is(err, repository.ErrRefreshTokenRevoked) {
					t.Errorf("renouvellement de %s: %v", hash, err)
				}
			}
		})
	}

	if got := f.sessionHashes(t, other); !slices.Equal(got, []string{otherPrefix}) {
		t.Errorf("sessions de l'autre compte = %v", got)
	}
	if got := f.activeAPITokens(t, other); got != 1 {
		t.Errorf("tokens d'accès de l'autre compte = %d", got)
	}
	if err := f.createAPIToken(other, otherPrefix+"-2", time.Time{}); err != nil {
		t.Errorf("compte dont le mot de passe n'a jamais changé: %v", err)
	}
}

func TestChangePasswordIsAtomic(t *testing.T) {
	f := newPasswordFixture(t)
	ctx := context.Background()
	other, otherPrefix := seedUser(t, f.pool)
	createSession(t, f.sessions, other, otherPrefix)
	userID, prefix := seedUser(t, f.pool)
	createSession(t, f.sessions, userID, prefix)
	if err := f.createAPIToken(userID, prefix, time.Now()); err != nil {
		t.Fatal(err)
	}

	assertUnchanged := func(t *testing.T) {
		t.Helper()
		if got := f.passwordHash(t, userID); got != "x" {
			t.Errorf("mot de passe = %q", got)
		}
		if got := f.sessionHashes(t, userID); !slices.Equal(got, []string{prefix}) {
			t.Errorf("sessions = %v", got)
		}
		if got := f.activeAPITokens(t, userID); got != 1 {
			t.Errorf("tokens d'accès actifs = %d", got)
		}
		var changedAt *time.Time
		if err := f.pool.QueryRow(ctx, `SELECT password_changed_at FROM users WHERE id = $1`, userID).Scan(&changedAt); err != nil || changedAt != nil {
			t.Errorf("date du changement = %v, %v", changedAt, err)
		}
	}

	t.Run("échec de la dernière écriture", func(t *testing.T) {
		failing := change(userID, prefix, prefix)
		failing.SessionTokenHash = otherPrefix // déjà pris : l'insertion de la session échoue
		if _, err := f.users.ChangePassword(ctx, failing); err == nil {
			t.Fatal("une erreur était attendue")
		}
		assertUnchanged(t)
	})
	t.Run("mot de passe changé depuis sa vérification", func(t *testing.T) {
		outdated := change(userID, prefix, prefix)
		outdated.CurrentHash = "ancien"
		if _, err := f.users.ChangePassword(ctx, outdated); !errors.Is(err, repository.ErrPasswordChanged) {
			t.Fatalf("erreur = %v", err)
		}
		assertUnchanged(t)
	})
}

func TestCreateAPITokenAfterPasswordChange(t *testing.T) {
	f := newPasswordFixture(t)
	userID, prefix := seedUser(t, f.pool)
	createSession(t, f.sessions, userID, prefix)

	before := time.Now()
	if _, err := f.users.ChangePassword(context.Background(), change(userID, prefix, prefix)); err != nil {
		t.Fatal(err)
	}
	after := time.Now()

	for name, issuedAt := range map[string]time.Time{"JWT antérieur": before, "JWT sans date": {}} {
		if err := f.createAPIToken(userID, prefix+name, issuedAt); !errors.Is(err, repository.ErrSessionOutdated) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := f.activeAPITokens(t, userID); got != 0 {
		t.Errorf("tokens d'accès créés = %d", got)
	}
	if err := f.createAPIToken(userID, prefix+"-after", after); err != nil {
		t.Errorf("JWT de la nouvelle session: %v", err)
	}
}

func TestCreatePasswordSessionAfterPasswordChange(t *testing.T) {
	f := newPasswordFixture(t)
	ctx := context.Background()
	userID, prefix := seedUser(t, f.pool)
	expiresAt := time.Now().Add(time.Hour)

	if err := f.sessions.CreatePasswordSession(ctx, userID, "x", prefix+"-before", expiresAt); err != nil {
		t.Fatalf("connexion avant le changement: %v", err)
	}
	if _, err := f.users.ChangePassword(ctx, change(userID, prefix, "")); err != nil {
		t.Fatal(err)
	}
	if err := f.sessions.CreatePasswordSession(ctx, userID, "x", prefix+"-old", expiresAt); !errors.Is(err, repository.ErrPasswordChanged) {
		t.Errorf("ancien mot de passe: %v", err)
	}
	if err := f.sessions.CreatePasswordSession(ctx, userID, "nouveau", prefix+"-after", expiresAt); err != nil {
		t.Errorf("nouveau mot de passe: %v", err)
	}
	if got := f.sessionHashes(t, userID); !slices.Equal(got, []string{prefix + "-after"}) {
		t.Errorf("sessions = %v", got)
	}
}

// Quel que soit l'ordre des transactions, ce que l'autre appareil tente pendant le
// changement ne lui laisse aucun accès.
func TestChangePasswordConcurrent(t *testing.T) {
	f := newPasswordFixture(t)
	ctx := context.Background()

	attempts := map[string]struct {
		run     func(userID int, prefix string) error
		refused error
	}{
		"renouvellement": {func(userID int, prefix string) error {
			return f.sessions.RotateRefreshToken(ctx, userID, prefix+"-b", prefix+"-b2", time.Now().Add(time.Hour))
		}, repository.ErrRefreshTokenRevoked},
		"connexion avec l'ancien mot de passe": {func(userID int, prefix string) error {
			return f.sessions.CreatePasswordSession(ctx, userID, "x", prefix+"-b2", time.Now().Add(time.Hour))
		}, repository.ErrPasswordChanged},
		"création d'un token d'accès": {func(userID int, prefix string) error {
			return f.createAPIToken(userID, prefix, time.Now().Add(-time.Minute))
		}, repository.ErrSessionOutdated},
	}
	for name, attempt := range attempts {
		t.Run(name, func(t *testing.T) {
			for i := range passwordRaces {
				userID, prefix := seedUser(t, f.pool)
				prefix = fmt.Sprintf("%s-%d", prefix, i)
				createSession(t, f.sessions, userID, prefix+"-a")
				createSession(t, f.sessions, userID, prefix+"-b")

				var changeErr, attemptErr error
				start := make(chan struct{})
				var wg sync.WaitGroup
				wg.Go(func() {
					<-start
					_, changeErr = f.users.ChangePassword(ctx, change(userID, prefix, prefix+"-a"))
				})
				wg.Go(func() {
					<-start
					attemptErr = attempt.run(userID, prefix)
				})
				close(start)
				wg.Wait()

				if changeErr != nil {
					t.Fatalf("changement: %v", changeErr)
				}
				if attemptErr != nil && !errors.Is(attemptErr, attempt.refused) {
					t.Fatalf("tentative: %v", attemptErr)
				}
				if got := f.sessionHashes(t, userID); !slices.Equal(got, []string{prefix + "-new"}) {
					t.Fatalf("sessions = %v", got)
				}
				if got := f.activeAPITokens(t, userID); got != 0 {
					t.Fatalf("tokens d'accès actifs = %d", got)
				}
			}
		})
	}
}

// holdUserLock bloque les transactions qui verrouillent le compte, jusqu'à l'appel de la
// fonction retournée.
func (f passwordFixture) holdUserLock(t *testing.T, userID int) (release func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback(ctx) }) // sans effet après release
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID); err != nil {
		t.Fatalf("verrouillage du compte: %v", err)
	}
	return func() {
		if err := tx.Rollback(ctx); err != nil {
			t.Errorf("libération du compte: %v", err)
		}
	}
}

// waitForBlocked attend que `want` transactions soient bloquées par un verrou.
func (f passwordFixture) waitForBlocked(t *testing.T, want int) {
	t.Helper()
	query := `
		SELECT COUNT(*) FROM pg_stat_activity
		WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0`
	blocked := 0
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if err := f.pool.QueryRow(context.Background(), query).Scan(&blocked); err != nil {
			t.Fatalf("lecture des verrous: %v", err)
		}
		if blocked >= want {
			return
		}
	}
	t.Fatalf("%d transactions bloquées, attendu %d", blocked, want)
}

// Lue avant le verrou, la date serait antérieure à des JWT dont la session est créée
// pendant l'attente : ils passeraient pour postérieurs au changement.
func TestChangePasswordReadsDateUnderLock(t *testing.T) {
	f := newPasswordFixture(t)
	ctx := context.Background()
	userID, prefix := seedUser(t, f.pool)

	if changedAt, err := f.users.GetPasswordChangedAt(ctx, userID); err != nil || changedAt != nil {
		t.Fatalf("avant tout changement: %v, %v", changedAt, err)
	}

	release := f.holdUserLock(t, userID)
	done := make(chan error, 1)
	go func() {
		_, err := f.users.ChangePassword(ctx, change(userID, prefix, ""))
		done <- err
	}()
	f.waitForBlocked(t, 1)
	blockedAt := time.Now().Truncate(time.Microsecond) // précision de PostgreSQL
	release()
	if err := <-done; err != nil {
		t.Fatalf("changement: %v", err)
	}

	changedAt, err := f.users.GetPasswordChangedAt(ctx, userID)
	if err != nil || changedAt == nil {
		t.Fatalf("date du changement: %v, %v", changedAt, err)
	}
	if changedAt.Before(blockedAt) {
		t.Errorf("date du changement %v lue avant le verrou (%v)", changedAt, blockedAt)
	}
}

func TestLinkIdentityAfterPasswordChange(t *testing.T) {
	f := newPasswordFixture(t)
	ctx := context.Background()
	identities := &repository.PgUserIdentityRepository{DB: f.pool}
	linked := func(t *testing.T, userID int) int {
		t.Helper()
		list, err := identities.ListByUserID(ctx, userID)
		if err != nil {
			t.Fatalf("lecture des identités: %v", err)
		}
		return len(list)
	}

	t.Run("après le changement", func(t *testing.T) {
		userID, prefix := seedUser(t, f.pool)
		before := time.Now()
		if _, err := f.users.ChangePassword(ctx, change(userID, prefix, "")); err != nil {
			t.Fatal(err)
		}
		for name, issuedAt := range map[string]time.Time{"JWT antérieur": before, "JWT sans date": {}} {
			if err := identities.Link(ctx, userID, external("google", prefix), issuedAt); !errors.Is(err, repository.ErrSessionOutdated) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if got := linked(t, userID); got != 0 {
			t.Errorf("identités liées = %d", got)
		}
		if err := identities.Link(ctx, userID, external("google", prefix), time.Now()); err != nil {
			t.Errorf("JWT de la nouvelle session: %v", err)
		}
	})

	// La liaison arrive pendant le changement, qui attend déjà le verrou : elle doit
	// l'attendre à son tour, puis voir sa date.
	t.Run("pendant le changement", func(t *testing.T) {
		userID, prefix := seedUser(t, f.pool)
		issuedAt := time.Now()
		release := f.holdUserLock(t, userID)

		changed, link := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := f.users.ChangePassword(ctx, change(userID, prefix, ""))
			changed <- err
		}()
		f.waitForBlocked(t, 1)
		go func() { link <- identities.Link(ctx, userID, external("google", prefix), issuedAt) }()
		f.waitForBlocked(t, 2)
		release()

		if err := <-changed; err != nil {
			t.Fatalf("changement: %v", err)
		}
		if err := <-link; !errors.Is(err, repository.ErrSessionOutdated) {
			t.Errorf("liaison: %v", err)
		}
		if got := linked(t, userID); got != 0 {
			t.Errorf("identités liées = %d", got)
		}
	})
}
