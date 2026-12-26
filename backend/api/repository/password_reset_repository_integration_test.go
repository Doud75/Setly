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
)

type resetFixture struct {
	emailFixture
	resets *repository.PgPasswordResetRepository
}

func newResetFixture(t *testing.T) resetFixture {
	f := newEmailFixture(t)
	return resetFixture{emailFixture: f, resets: &repository.PgPasswordResetRepository{DB: f.pool}}
}

func (f resetFixture) save(t *testing.T, userID int, hash string) {
	t.Helper()
	if err := f.resets.Save(context.Background(), model.PasswordResetLink{UserID: userID, TokenHash: hash, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatalf("lien %s: %v", hash, err)
	}
}

func (f resetFixture) reset(hash, session string) (model.PasswordResetResult, error) {
	return f.resets.Reset(context.Background(), model.PasswordReset{
		TokenHash: hash, NewHash: "nouveau", SessionTokenHash: session, SessionExpiresAt: time.Now().Add(time.Hour),
	})
}

func (f resetFixture) assertRefused(t *testing.T, name, hash string) {
	t.Helper()
	if _, err := f.reset(hash, hash+"-s"); !errors.Is(err, repository.ErrInvalidPasswordReset) {
		t.Errorf("lien %s: %v", name, err)
	}
	if _, err := f.resets.FindUserID(context.Background(), hash); !errors.Is(err, repository.ErrInvalidPasswordReset) {
		t.Errorf("lecture du lien %s: %v", name, err)
	}
}

func TestPasswordResetClosesAccess(t *testing.T) {
	f := newResetFixture(t)
	userID, prefix := seedUser(t, f.pool)
	email := prefix + "@exemple.test"
	f.request(t, userID, email, prefix+"-e")
	f.confirm(t, prefix+"-e")
	f.request(t, userID, "autre-"+email, prefix+"-e2")
	createSession(t, f.sessions, userID, prefix+"-old")
	if err := f.createAPIToken(userID, prefix, time.Now()); err != nil {
		t.Fatal(err)
	}

	f.save(t, userID, prefix+"-1")
	f.save(t, userID, prefix+"-2")
	f.assertRefused(t, "remplacé", prefix+"-1")
	f.assertRefused(t, "inconnu", prefix+"-0")
	if hash := f.passwordHash(t, userID); hash != "x" {
		t.Errorf("mot de passe modifié par un lien refusé: %q", hash)
	}

	result, err := f.reset(prefix+"-2", prefix+"-new")
	if err != nil || result != (model.PasswordResetResult{PasswordResetTarget: model.PasswordResetTarget{UserID: userID, Username: prefix, Email: email}}) {
		t.Fatalf("résultat = %+v, %v", result, err)
	}
	if hash := f.passwordHash(t, userID); hash != "nouveau" {
		t.Errorf("hash = %q", hash)
	}
	if hashes := f.sessionHashes(t, userID); len(hashes) != 1 || hashes[0] != prefix+"-new" {
		t.Errorf("sessions = %v", hashes)
	}
	if n := f.activeAPITokens(t, userID); n != 0 {
		t.Errorf("%d tokens API actifs", n)
	}
	f.assertStatus(t, userID, email, "")
	if changedAt, err := f.users.GetPasswordChangedAt(context.Background(), userID); err != nil || changedAt == nil {
		t.Errorf("date du changement = %v, %v", changedAt, err)
	}
	f.assertRefused(t, "déjà utilisé", prefix+"-2")
}

func TestPasswordResetConcurrent(t *testing.T) {
	f := newResetFixture(t)
	for range passwordRaces {
		userID, prefix := seedUser(t, f.pool)
		f.save(t, userID, prefix)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i, session := range []string{prefix + "-a", prefix + "-b"} {
			wg.Go(func() { _, errs[i] = f.reset(prefix, session) })
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), repository.ErrInvalidPasswordReset) {
			t.Fatalf("utilisations simultanées: %v", errs)
		}
		if hashes := f.sessionHashes(t, userID); len(hashes) != 1 {
			t.Fatalf("sessions = %v", hashes)
		}
	}
}

func TestPasswordResetIsCancelled(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	for name, cancel := range map[string]func(t *testing.T, userID int, prefix string){
		"expiration": func(t *testing.T, userID int, _ string) {
			if _, err := f.pool.Exec(ctx, `UPDATE password_resets SET expires_at = NOW() - INTERVAL '1 minute' WHERE user_id = $1`, userID); err != nil {
				t.Fatal(err)
			}
		},
		"changement de mot de passe": func(t *testing.T, userID int, prefix string) {
			if _, err := f.users.ChangePassword(ctx, change(userID, prefix, "")); err != nil {
				t.Fatal(err)
			}
		},
		"nouvel email": func(t *testing.T, userID int, prefix string) {
			f.request(t, userID, prefix+"@exemple.test", prefix+"-e")
			f.confirm(t, prefix+"-e")
		},
		"retrait de l'email": func(t *testing.T, userID int, _ string) {
			if _, err := f.emails.Remove(ctx, userID, time.Now()); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			userID, prefix := seedUser(t, f.pool)
			f.save(t, userID, prefix)
			cancel(t, userID, prefix)
			f.assertRefused(t, name, prefix)
		})
	}

	expired, expiredPrefix := seedUser(t, f.pool)
	valid, validPrefix := seedUser(t, f.pool)
	f.save(t, expired, expiredPrefix)
	f.save(t, valid, validPrefix)
	if _, err := f.pool.Exec(ctx, `UPDATE password_resets SET expires_at = NOW() - INTERVAL '1 minute' WHERE user_id = $1`, expired); err != nil {
		t.Fatal(err)
	}
	if err := f.resets.CleanExpired(ctx); err != nil {
		t.Fatal(err)
	}
	if id, err := f.resets.FindUserID(ctx, validPrefix); err != nil || id != valid {
		t.Errorf("lien valable nettoyé: %d, %v", id, err)
	}
	var left int
	if err := f.pool.QueryRow(ctx, `SELECT COUNT(*) FROM password_resets WHERE user_id = $1`, expired).Scan(&left); err != nil || left != 0 {
		t.Errorf("liens expirés restants = %d, %v", left, err)
	}
}

func TestPasswordResetTarget(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	userID, prefix := seedUser(t, f.pool)
	email := prefix + "@exemple.test"
	f.request(t, userID, email, prefix)

	if target, err := f.resets.FindTarget(ctx, prefix); err != nil || target != (model.PasswordResetTarget{UserID: userID, Username: prefix}) {
		t.Errorf("sans email confirmé = %+v, %v", target, err)
	}
	if _, err := f.resets.FindTarget(ctx, email); !errors.Is(err, repository.ErrPasswordResetTarget) {
		t.Errorf("email en attente: %v", err)
	}
	f.confirm(t, prefix)
	for _, identifier := range []string{prefix, email, strings.ToUpper(email)} {
		if target, err := f.resets.FindTarget(ctx, identifier); err != nil || target.UserID != userID || target.Email != email {
			t.Errorf("%s = %+v, %v", identifier, target, err)
		}
	}
	// Un autre compte prend cette adresse comme nom d'utilisateur.
	squatter, _ := seedUser(t, f.pool)
	if _, err := f.pool.Exec(ctx, `UPDATE users SET username = $1 WHERE id = $2`, email, squatter); err != nil {
		t.Fatal(err)
	}
	if target, err := f.resets.FindTarget(ctx, email); err != nil || target.UserID != userID {
		t.Errorf("demande détournée = %+v, %v", target, err)
	}
	link := model.PasswordResetLink{UserID: userID, Email: "ancienne@exemple.test", TokenHash: prefix, ExpiresAt: time.Now().Add(time.Hour)}
	if err := f.resets.Save(ctx, link); !errors.Is(err, repository.ErrPasswordResetTarget) {
		t.Errorf("adresse changée entre-temps: %v", err)
	}
}

// L'admin connaît le premier mot de passe et a pu confirmer sa propre adresse.
func TestPasswordChangeRemovesEmailOfAccountCreatedByAdmin(t *testing.T) {
	f := newResetFixture(t)
	ctx := context.Background()
	for name, setPassword := range map[string]func(t *testing.T, userID int, prefix string){
		"changement": func(t *testing.T, userID int, prefix string) {
			if _, err := f.users.ChangePassword(ctx, change(userID, prefix, "")); err != nil {
				t.Fatal(err)
			}
		},
		"réinitialisation": func(t *testing.T, userID int, prefix string) {
			f.save(t, userID, prefix+"-r")
			if result, err := f.reset(prefix+"-r", prefix+"-s"); err != nil || !result.EmailRemoved || result.Email == "" {
				t.Fatalf("résultat = %+v, %v", result, err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, seed := seedUser(t, f.pool)
			var bandID int
			if err := f.pool.QueryRow(ctx, `INSERT INTO bands (name) VALUES ($1) RETURNING id`, seed).Scan(&bandID); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { f.pool.Exec(ctx, `DELETE FROM bands WHERE id = $1`, bandID) })
			username := seed + "-m"
			cleanupUsername(t, f.pool, username)
			user, err := f.users.CreateUserAndAddToBand(ctx, bandID, username, "x", "member")
			if err != nil {
				t.Fatal(err)
			}
			f.request(t, user.ID, username+"@exemple.test", username)
			f.confirm(t, username)
			if status, err := f.emails.GetStatus(ctx, user.ID); err != nil || !status.RemovedOnPasswordChange {
				t.Errorf("annonce = %+v, %v", status, err)
			}
			setPassword(t, user.ID, username)
			f.assertStatus(t, user.ID, "", "")

			// Une seule fois : l'adresse ajoutée ensuite est celle du membre.
			f.request(t, user.ID, username+"@exemple.test", username+"-2")
			f.confirm(t, username+"-2")
			if status, err := f.emails.GetStatus(ctx, user.ID); err != nil || status.RemovedOnPasswordChange {
				t.Errorf("annonce ensuite = %+v, %v", status, err)
			}
		})
	}
}
