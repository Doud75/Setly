package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/auth"
	"setlist/cache"

	"github.com/jackc/pgx/v5"
	"go.uber.org/mock/gomock"
)

var zoeTarget = model.PasswordResetTarget{UserID: 1, Username: "zoe", Email: zoeEmail}

type resetFixture struct {
	*emailFixture
	PasswordResetService
	resets *mocks.MockPasswordResetRepository
}

func newResetFixture(t *testing.T) *resetFixture {
	f := newEmailFixture(t)
	resets := mocks.NewMockPasswordResetRepository(gomock.NewController(t))
	return &resetFixture{emailFixture: f, resets: resets, PasswordResetService: PasswordResetService{
		Users:  UserService{UserRepo: f.users, JWTSecret: "testsecret"},
		Resets: resets, Email: f.EmailService, PublicURL: f.EmailService.PublicURL,
	}}
}

func (f *resetFixture) ask(t *testing.T, ip, identifier string) {
	t.Helper()
	if err := f.PasswordResetService.Request(context.Background(), ip, ForgotPasswordPayload{identifier}); err != nil {
		t.Fatalf("demande: %v", err)
	}
	f.runBackground()
}

var resetLinkPattern = regexp.MustCompile(`https://setly\.test/reset-password#([A-Z2-7]{26,})\n`)

func TestPasswordReset_SendsLink(t *testing.T) {
	f := newResetFixture(t)
	var saved model.PasswordResetLink
	f.resets.EXPECT().FindTarget(gomock.Any(), "zoe").Return(zoeTarget, nil)
	f.resets.EXPECT().Save(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, link model.PasswordResetLink) error {
		saved = link
		return nil
	})
	f.ask(t, "203.0.113.1", " zoe ")

	if len(f.sender.sent) != 1 || f.sender.sent[0].To != zoeEmail {
		t.Fatalf("envois = %+v", f.sender.sent)
	}
	match := resetLinkPattern.FindStringSubmatch(f.sender.sent[0].Body)
	if match == nil {
		t.Fatalf("lien absent: %q", f.sender.sent[0].Body)
	}
	if saved.UserID != 1 || saved.Email != zoeEmail || saved.TokenHash != sha256Hex(match[1]) {
		t.Errorf("lien enregistré = %+v", saved)
	}
	if left := time.Until(saved.ExpiresAt); left < 59*time.Minute || left > time.Hour {
		t.Errorf("valable %v", left)
	}
	if strings.Contains(f.logs.String(), match[1]) {
		t.Error("token journalisé")
	}
}

// La réponse part avant toute recherche : rien ne peut distinguer ces cas.
func TestPasswordReset_AnswerRevealsNothing(t *testing.T) {
	for name, found := range map[string]struct {
		target model.PasswordResetTarget
		err    error
	}{
		"compte inconnu":    {err: repository.ErrPasswordResetTarget},
		"sans email":        {target: model.PasswordResetTarget{UserID: 1, Username: "zoe"}},
		"base en panne":     {err: errors.New("db down")},
		"compte avec email": {target: zoeTarget},
	} {
		t.Run(name, func(t *testing.T) {
			f := newResetFixture(t)
			// gomock échoue si la recherche précède la réponse.
			if err := f.PasswordResetService.Request(context.Background(), "203.0.113.1", ForgotPasswordPayload{"zoe-secret"}); err != nil {
				t.Fatalf("réponse = %v", err)
			}
			f.resets.EXPECT().FindTarget(gomock.Any(), "zoe-secret").Return(found.target, found.err)
			expected := 0
			if found.target.Email != "" {
				expected = 1
				f.resets.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil)
			}
			f.runBackground()
			if len(f.sender.sent) != expected {
				t.Errorf("%d envois, attendu %d", len(f.sender.sent), expected)
			}
			if strings.Contains(f.logs.String(), "zoe-secret") {
				t.Errorf("saisie journalisée: %s", f.logs.String())
			}
		})
	}
}

func TestPasswordReset_Limits(t *testing.T) {
	ctx := context.Background()
	t.Run("par IP, visible", func(t *testing.T) {
		f := newResetFixture(t)
		f.resets.EXPECT().FindTarget(gomock.Any(), gomock.Any()).Return(model.PasswordResetTarget{}, repository.ErrPasswordResetTarget).Times(20)
		for range 20 {
			f.ask(t, "203.0.113.1", "inconnu")
		}
		if err := f.PasswordResetService.Request(ctx, "203.0.113.1", ForgotPasswordPayload{"inconnu"}); !errors.Is(err, ErrTooManyEmails) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("par compte, muette et sans toucher au lien précédent", func(t *testing.T) {
		f := newResetFixture(t)
		f.resets.EXPECT().FindTarget(gomock.Any(), "zoe").Return(zoeTarget, nil).AnyTimes()
		f.resets.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil).Times(10)
		for _, want := range []int{5, 10, 10} { // 5 par heure, 10 par jour
			for i := range 7 {
				f.ask(t, "203.0.113."+string(rune('1'+i)), "zoe")
			}
			if len(f.sender.sent) != want {
				t.Fatalf("%d envois, attendu %d", len(f.sender.sent), want)
			}
			f.emailFixture.redis.FastForward(time.Hour + time.Second)
		}
	})
	t.Run("sans Redis", func(t *testing.T) {
		f := newResetFixture(t)
		f.emailFixture.redis.Close()
		if err := f.PasswordResetService.Request(ctx, "203.0.113.1", ForgotPasswordPayload{"zoe"}); !errors.Is(err, cache.ErrUnavailable) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("saisie invalide", func(t *testing.T) {
		f := newResetFixture(t)
		for _, identifier := range []string{"", "  ", strings.Repeat("a", 255)} {
			var invalid *ValidationError
			if err := f.PasswordResetService.Request(ctx, "203.0.113.1", ForgotPasswordPayload{identifier}); !errors.As(err, &invalid) {
				t.Errorf("%d caractères: %v", len(identifier), err)
			}
		}
	})
}

func TestPasswordReset_Reset(t *testing.T) {
	ctx := context.Background()
	bands := []model.BandWithRole{{ID: 7, IsDefault: true}}
	payload := ResetPasswordPayload{Token: "TOKEN", NewPassword: "Password123!"}

	for name, emailRemoved := range map[string]bool{"compte ordinaire": false, "compte créé par un admin": true} {
		t.Run(name, func(t *testing.T) {
			f := newResetFixture(t)
			f.resets.EXPECT().FindUserID(ctx, sha256Hex("TOKEN")).Return(1, nil)
			f.users.EXPECT().FindBandsWithRoleByUserID(ctx, 1).Return(bands, nil)
			var reset model.PasswordReset
			f.resets.EXPECT().Reset(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, r model.PasswordReset) (model.PasswordResetResult, error) {
				reset = r
				return model.PasswordResetResult{PasswordResetTarget: zoeTarget, EmailRemoved: emailRemoved}, nil
			})
			session, err := f.PasswordResetService.Reset(ctx, payload)
			if err != nil {
				t.Fatal(err)
			}
			if reset.TokenHash != sha256Hex("TOKEN") || !auth.CheckPasswordHash("Password123!", reset.NewHash) {
				t.Errorf("réinitialisation = %+v", reset)
			}
			if session.Token == "" || reset.SessionTokenHash != mustHash(t, session.RefreshToken) || *session.DefaultBandID != 7 {
				t.Errorf("session = %+v", session)
			}
			f.runBackground()
			if len(f.sender.sent) != 1 || f.sender.sent[0].To != zoeEmail || strings.Contains(f.sender.sent[0].Body, "n'y est plus liée") != emailRemoved {
				t.Errorf("information = %+v", f.sender.sent)
			}
		})
	}

	t.Run("lien refusé", func(t *testing.T) {
		f := newResetFixture(t)
		f.resets.EXPECT().FindUserID(ctx, gomock.Any()).Return(0, repository.ErrInvalidPasswordReset)
		if _, err := f.PasswordResetService.Reset(ctx, payload); !errors.Is(err, repository.ErrInvalidPasswordReset) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("lien utilisé entre-temps", func(t *testing.T) {
		f := newResetFixture(t)
		f.resets.EXPECT().FindUserID(ctx, gomock.Any()).Return(1, nil)
		f.users.EXPECT().FindBandsWithRoleByUserID(ctx, 1).Return(nil, nil)
		f.resets.EXPECT().Reset(ctx, gomock.Any()).Return(model.PasswordResetResult{}, repository.ErrInvalidPasswordReset)
		if session, err := f.PasswordResetService.Reset(ctx, payload); session != nil || !errors.Is(err, repository.ErrInvalidPasswordReset) {
			t.Errorf("session = %v, erreur = %v", session, err)
		}
		if f.runBackground(); len(f.sender.sent) != 0 {
			t.Error("email envoyé malgré le refus")
		}
	})
	t.Run("mot de passe trop faible : le lien reste valable", func(t *testing.T) {
		f := newResetFixture(t) // gomock échoue si Reset est appelé
		f.resets.EXPECT().FindUserID(ctx, gomock.Any()).Return(1, nil)
		var invalid *ValidationError
		if _, err := f.PasswordResetService.Reset(ctx, ResetPasswordPayload{"TOKEN", "court"}); !errors.As(err, &invalid) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("emails désactivés", func(t *testing.T) {
		f := newResetFixture(t)
		f.PasswordResetService.Email = nil
		f.resets.EXPECT().FindUserID(ctx, gomock.Any()).Return(1, nil)
		f.users.EXPECT().FindBandsWithRoleByUserID(ctx, 1).Return(nil, nil)
		f.resets.EXPECT().Reset(ctx, gomock.Any()).Return(model.PasswordResetResult{PasswordResetTarget: zoeTarget}, nil)
		if _, err := f.PasswordResetService.Reset(ctx, payload); err != nil {
			t.Error(err)
		}
	})
}

func TestPasswordReset_CreateLink(t *testing.T) {
	ctx := context.Background()
	f := newResetFixture(t)
	f.users.EXPECT().FindUserByUsername(ctx, "zoe").Return(model.User{ID: 1, Username: "zoe"}, nil)
	f.users.EXPECT().FindUserByUsername(ctx, "inconnu").Return(model.User{}, pgx.ErrNoRows)
	f.resets.EXPECT().Save(ctx, gomock.Cond(func(l model.PasswordResetLink) bool { return l.UserID == 1 && l.Email == "" })).Return(nil)
	link, err := f.CreateLink(ctx, "zoe")
	if err != nil || !resetLinkPattern.MatchString(link+"\n") {
		t.Errorf("lien = %q, %v", link, err)
	}
	if _, err := f.CreateLink(ctx, "inconnu"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("inconnu: %v", err)
	}
	if len(f.sender.sent) != 0 {
		t.Error("email envoyé par la commande")
	}
}
