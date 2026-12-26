package repository_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"setlist/api/model"
	"setlist/api/repository"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type emailFixture struct {
	passwordFixture
	emails *repository.PgUserEmailRepository
}

func newEmailFixture(t *testing.T) emailFixture {
	f := newPasswordFixture(t)
	return emailFixture{passwordFixture: f, emails: &repository.PgUserEmailRepository{DB: f.pool}}
}

func pendingEmail(email, tokenHash string) model.EmailConfirmation {
	return model.EmailConfirmation{Email: email, TokenHash: tokenHash, ExpiresAt: time.Now().Add(time.Hour)}
}

func (f emailFixture) request(t *testing.T, userID int, email, tokenHash string) {
	t.Helper()
	if err := f.emails.SavePending(context.Background(), userID, pendingEmail(email, tokenHash), time.Now()); err != nil {
		t.Fatalf("demande de %s: %v", email, err)
	}
}

func (f emailFixture) confirm(t *testing.T, tokenHash string) model.EmailChange {
	t.Helper()
	change, err := f.emails.Confirm(context.Background(), tokenHash)
	if err != nil {
		t.Fatalf("confirmation: %v", err)
	}
	return change
}

func (f emailFixture) expire(t *testing.T, userID int) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), `UPDATE email_confirmations SET expires_at = NOW() - INTERVAL '1 minute' WHERE user_id = $1`, userID); err != nil {
		t.Fatal(err)
	}
}

// assertStatus compare les adresses, vides si absentes.
func (f emailFixture) assertStatus(t *testing.T, userID int, email, pending string) {
	t.Helper()
	status, err := f.emails.GetStatus(context.Background(), userID)
	if err != nil {
		t.Fatalf("lecture: %v", err)
	}
	value := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	if value(status.Email) != email || value(status.Pending) != pending {
		t.Errorf("email = %q, en attente = %q ; attendu %q, %q", value(status.Email), value(status.Pending), email, pending)
	}
	user, err := (&repository.PgInfoRepository{DB: f.pool}).GetUserByID(context.Background(), userID)
	if err != nil || user.HasEmail != (email != "") {
		t.Errorf("HasEmail = %v, %v", user.HasEmail, err)
	}
}

func (f emailFixture) assertInvalid(t *testing.T, name, tokenHash string) {
	t.Helper()
	if _, err := f.emails.Confirm(context.Background(), tokenHash); !errors.Is(err, repository.ErrInvalidEmailToken) {
		t.Errorf("lien %s: %v", name, err)
	}
}

func TestUserEmailLifecycle(t *testing.T) {
	f := newEmailFixture(t)
	ctx := context.Background()
	userID, prefix := seedUser(t, f.pool)
	first, second := prefix+"@exemple.test", prefix+"-2@exemple.test"

	f.assertStatus(t, userID, "", "")
	f.assertInvalid(t, "inconnu", prefix+"-inconnu")

	// La dernière demande remplace les autres.
	f.request(t, userID, second, prefix+"-t0")
	f.request(t, userID, first, prefix+"-t1")
	f.assertInvalid(t, "remplacé", prefix+"-t0")
	f.assertStatus(t, userID, "", first)

	if change := f.confirm(t, prefix+"-t1"); change != (model.EmailChange{UserID: userID, Username: prefix, NewEmail: first}) {
		t.Errorf("confirmation = %+v", change)
	}
	f.assertStatus(t, userID, first, "")
	f.assertInvalid(t, "déjà utilisé", prefix+"-t1")

	// L'ancienne adresse reste active jusqu'à la confirmation.
	f.request(t, userID, second, prefix+"-t2")
	f.assertStatus(t, userID, first, second)
	if change := f.confirm(t, prefix+"-t2"); change.PreviousEmail != first || change.NewEmail != second {
		t.Errorf("changement = %+v", change)
	}
	f.assertStatus(t, userID, second, "")

	// Le retrait supprime l'adresse confirmée et la demande.
	f.request(t, userID, first, prefix+"-t3")
	change, err := f.emails.Remove(ctx, userID, time.Now())
	if err != nil || change != (model.EmailChange{UserID: userID, Username: prefix, PreviousEmail: second}) {
		t.Errorf("retrait = %+v, %v", change, err)
	}
	f.assertStatus(t, userID, "", "")
	f.assertInvalid(t, "retiré", prefix+"-t3")
	if change, err := f.emails.Remove(ctx, userID, time.Now()); err != nil || change.PreviousEmail != "" {
		t.Errorf("second retrait = %+v, %v", change, err)
	}
}

func TestUserEmailExpiration(t *testing.T) {
	f := newEmailFixture(t)
	ctx := context.Background()
	expired, prefix := seedUser(t, f.pool)
	valid, validPrefix := seedUser(t, f.pool)
	email := prefix + "@exemple.test"

	f.request(t, expired, email, prefix)
	f.expire(t, expired)
	f.assertInvalid(t, "expiré", prefix)
	f.assertStatus(t, expired, "", "")
	if err := f.emails.RenewPending(ctx, expired, pendingEmail(email, prefix+"-2"), time.Now()); !errors.Is(err, repository.ErrNoPendingEmail) {
		t.Errorf("renvoi après expiration: %v", err)
	}

	f.request(t, valid, validPrefix+"@exemple.test", validPrefix)
	if err := f.emails.CleanExpired(ctx); err != nil {
		t.Fatal(err)
	}
	var remaining []int32
	if err := f.pool.QueryRow(ctx, `SELECT array_agg(user_id) FROM email_confirmations WHERE user_id = ANY($1)`, []int{expired, valid}).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 1 || int(remaining[0]) != valid {
		t.Errorf("demandes restantes = %v, attendu %d", remaining, valid)
	}
}

func TestRenewPendingEmail(t *testing.T) {
	f := newEmailFixture(t)
	ctx := context.Background()
	userID, prefix := seedUser(t, f.pool)
	email := prefix + "@exemple.test"

	if err := f.emails.RenewPending(ctx, userID, pendingEmail(email, prefix), time.Now()); !errors.Is(err, repository.ErrNoPendingEmail) {
		t.Errorf("sans demande: %v", err)
	}
	f.request(t, userID, email, prefix+"-t1")
	if err := f.emails.RenewPending(ctx, userID, pendingEmail("autre-"+email, prefix+"-t2"), time.Now()); !errors.Is(err, repository.ErrNoPendingEmail) {
		t.Errorf("adresse remplacée entre-temps: %v", err)
	}
	if err := f.emails.RenewPending(ctx, userID, pendingEmail(email, prefix+"-t2"), time.Now()); err != nil {
		t.Fatal(err)
	}
	f.assertInvalid(t, "remplacé", prefix+"-t1")
	f.confirm(t, prefix+"-t2")
	f.assertStatus(t, userID, email, "")
}

func TestConfirmEmailTakenByAnotherAccount(t *testing.T) {
	f := newEmailFixture(t)
	owner, prefix := seedUser(t, f.pool)
	other, otherPrefix := seedUser(t, f.pool)
	email, old := prefix+"@exemple.test", otherPrefix+"@exemple.test"

	f.request(t, other, old, otherPrefix+"-t1")
	f.confirm(t, otherPrefix+"-t1")
	// Une demande en attente ne réserve pas l'adresse.
	f.request(t, other, strings.ToUpper(email), otherPrefix+"-t2")
	f.request(t, owner, email, prefix)
	f.confirm(t, prefix)

	if _, err := f.emails.Confirm(context.Background(), otherPrefix+"-t2"); !errors.Is(err, repository.ErrEmailTaken) {
		t.Errorf("adresse prise, à la casse près: %v", err)
	}
	f.assertStatus(t, other, old, strings.ToUpper(email))
	f.assertStatus(t, owner, email, "")
}

func TestConfirmEmailConcurrent(t *testing.T) {
	f := newEmailFixture(t)
	ctx := context.Background()

	// race lance les deux confirmations ensemble et attend un seul succès.
	race := func(t *testing.T, hashes [2]string, refused error) {
		t.Helper()
		var errs [2]error
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, hash := range hashes {
			wg.Go(func() {
				<-start
				_, errs[i] = f.emails.Confirm(ctx, hash)
			})
		}
		close(start)
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs[:]...), refused) {
			t.Fatalf("erreurs = %v", errs)
		}
	}

	t.Run("même adresse, deux comptes", func(t *testing.T) {
		for range passwordRaces {
			a, prefix := seedUser(t, f.pool)
			b, _ := seedUser(t, f.pool)
			f.request(t, a, prefix+"@exemple.test", prefix+"-a")
			f.request(t, b, strings.ToUpper(prefix)+"@exemple.test", prefix+"-b")
			race(t, [2]string{prefix + "-a", prefix + "-b"}, repository.ErrEmailTaken)
		}
	})
	t.Run("même lien", func(t *testing.T) {
		for range passwordRaces {
			userID, prefix := seedUser(t, f.pool)
			f.request(t, userID, prefix+"@exemple.test", prefix)
			race(t, [2]string{prefix, prefix}, repository.ErrInvalidEmailToken)
		}
	})
}

// errorRecorder note les codes d'erreur renvoyés par PostgreSQL, qui sont aussi ceux qu'il
// journalise.
type errorRecorder struct {
	mu    sync.Mutex
	codes []string
}

func (r *errorRecorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (r *errorRecorder) TraceQueryEnd(_ context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	var pgErr *pgconn.PgError
	if errors.As(data.Err, &pgErr) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.codes = append(r.codes, pgErr.Code)
	}
}

// PostgreSQL écrit l'adresse dans son journal quand l'index unique refuse une ligne.
func TestConfirmEmailNeverViolatesUniqueIndex(t *testing.T) {
	f := newEmailFixture(t)
	ctx := context.Background()
	recorder := &errorRecorder{}
	config := f.pool.Config()
	config.ConnConfig.Tracer = recorder
	traced, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer traced.Close()
	emails := &repository.PgUserEmailRepository{DB: traced}

	owner, prefix := seedUser(t, f.pool)
	other, otherPrefix := seedUser(t, f.pool)
	email := prefix + "@exemple.test"
	f.request(t, owner, email, prefix)
	f.request(t, other, strings.ToUpper(email), otherPrefix)

	// Les deux confirmations attendent le même verrou : aucune n'a encore cherché l'adresse.
	lock, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	if _, err := lock.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('user-email:' || $1::text, 0))`, email); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for _, hash := range []string{prefix, otherPrefix} {
		go func() {
			_, err := emails.Confirm(ctx, hash)
			results <- err
		}()
	}
	f.waitForBlocked(t, 2)
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) || !errors.Is(errors.Join(first, second), repository.ErrEmailTaken) {
		t.Errorf("erreurs = %v, %v", first, second)
	}
	if len(recorder.codes) != 0 {
		t.Errorf("PostgreSQL a refusé des requêtes: %v", recorder.codes)
	}
}

// Un intrus a demandé la confirmation de son adresse avant que le membre change son mot
// de passe.
func TestChangePasswordCancelsPendingEmail(t *testing.T) {
	f := newEmailFixture(t)
	ctx := context.Background()
	userID, prefix := seedUser(t, f.pool)
	other, otherPrefix := seedUser(t, f.pool)
	confirmed, intruder := prefix+"@exemple.test", prefix+"-intrus@exemple.test"

	f.request(t, userID, confirmed, prefix+"-t1")
	f.confirm(t, prefix+"-t1")
	f.request(t, userID, intruder, prefix+"-t2")
	f.request(t, other, otherPrefix+"@exemple.test", otherPrefix)

	// Un changement refusé ne supprime rien.
	outdated := change(userID, prefix, "")
	outdated.CurrentHash = "ancien"
	if _, err := f.users.ChangePassword(ctx, outdated); !errors.Is(err, repository.ErrPasswordChanged) {
		t.Fatal(err)
	}
	f.assertStatus(t, userID, confirmed, intruder)

	before := time.Now().Add(-time.Minute)
	if _, err := f.users.ChangePassword(ctx, change(userID, prefix, "")); err != nil {
		t.Fatal(err)
	}
	f.assertInvalid(t, "de l'intrus", prefix+"-t2")
	f.assertStatus(t, userID, confirmed, "")
	f.assertStatus(t, other, "", otherPrefix+"@exemple.test")

	// La session de l'intrus ne peut plus rien demander ni retirer.
	if err := f.emails.SavePending(ctx, userID, pendingEmail(intruder, prefix+"-t3"), before); !errors.Is(err, repository.ErrSessionOutdated) {
		t.Errorf("nouvelle demande: %v", err)
	}
	if _, err := f.emails.Remove(ctx, userID, before); !errors.Is(err, repository.ErrSessionOutdated) {
		t.Errorf("retrait: %v", err)
	}
	f.assertStatus(t, userID, confirmed, "")

	// Demande postérieure au changement : une ancienne session ne peut pas la renouveler.
	later := time.Now().Add(time.Minute)
	if err := f.emails.SavePending(ctx, userID, pendingEmail(intruder, prefix+"-t4"), later); err != nil {
		t.Errorf("demande de la nouvelle session: %v", err)
	}
	if err := f.emails.RenewPending(ctx, userID, pendingEmail(intruder, prefix+"-t5"), before); !errors.Is(err, repository.ErrSessionOutdated) {
		t.Errorf("renvoi: %v", err)
	}
}

// La demande ou la confirmation arrive pendant le changement, qui attend déjà le verrou :
// elle doit l'attendre à son tour, puis voir son effet.
func TestEmailDuringPasswordChange(t *testing.T) {
	f := newEmailFixture(t)
	ctx := context.Background()
	sessionIssuedAt := time.Now().Add(-time.Minute)

	attempts := map[string]struct {
		run     func(userID int, prefix string) error
		refused error
	}{
		"demande": {func(userID int, prefix string) error {
			return f.emails.SavePending(ctx, userID, pendingEmail(prefix+"-2@exemple.test", prefix+"-t2"), sessionIssuedAt)
		}, repository.ErrSessionOutdated},
		"confirmation": {func(_ int, prefix string) error {
			_, err := f.emails.Confirm(ctx, prefix+"-t1")
			return err
		}, repository.ErrInvalidEmailToken},
	}
	for name, attempt := range attempts {
		t.Run(name, func(t *testing.T) {
			userID, prefix := seedUser(t, f.pool)
			f.request(t, userID, prefix+"@exemple.test", prefix+"-t1")
			release := f.holdUserLock(t, userID)

			changed, attempted := make(chan error, 1), make(chan error, 1)
			go func() {
				_, err := f.users.ChangePassword(ctx, change(userID, prefix, ""))
				changed <- err
			}()
			f.waitForBlocked(t, 1)
			go func() { attempted <- attempt.run(userID, prefix) }()
			f.waitForBlocked(t, 2)
			release()

			if err := <-changed; err != nil {
				t.Fatalf("changement: %v", err)
			}
			if err := <-attempted; !errors.Is(err, attempt.refused) {
				t.Errorf("tentative: %v", err)
			}
			f.assertStatus(t, userID, "", "")
		})
	}
}
