package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"setlist/api/apierror"
	"setlist/api/middleware"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/api/service"
	"setlist/auth"
	"setlist/cache"
	"setlist/mailer"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.uber.org/mock/gomock"
)

func TestMapEmailError(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{fmt.Errorf("%w: panne", cache.ErrUnavailable), http.StatusServiceUnavailable, apierror.ErrServiceUnavailable},
		{service.ErrTooManyAttempts, http.StatusTooManyRequests, apierror.ErrRateLimited},
		{service.ErrTooManyEmails, http.StatusTooManyRequests, apierror.ErrRateLimited},
		{service.ErrWrongCurrentPassword, http.StatusUnauthorized, apierror.ErrWrongCurrentPassword},
		{&service.ValidationError{Msg: "x"}, http.StatusBadRequest, apierror.ErrValidationFailed},
		{repository.ErrSessionOutdated, http.StatusUnauthorized, apierror.ErrSessionOutdated},
		{repository.ErrNoPendingEmail, http.StatusNotFound, apierror.ErrNotFound},
		{repository.ErrInvalidEmailToken, http.StatusBadRequest, apierror.ErrInvalidEmailToken},
		{repository.ErrEmailTaken, http.StatusConflict, apierror.ErrEmailTaken},
		{errors.New("db down"), http.StatusInternalServerError, apierror.ErrInternal},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			assertAppError(t, mapEmailError(tc.err, "test"), tc.wantStatus, tc.wantCode)
		})
	}
}

type stubSender struct {
	err  error
	sent []mailer.Message
}

func (s *stubSender) Send(_ context.Context, message mailer.Message) error {
	s.sent = append(s.sent, message)
	return s.err
}

func (s *stubSender) Rehearse(context.Context, string) error { return s.err }

type emailHandlerFixture struct {
	EmailHandler
	sender   *stubSender
	redis    *miniredis.Miniredis
	client   *redis.Client
	users    *mocks.MockUserRepository
	sessions *mocks.MockRefreshTokenRepository
	emails   *mocks.MockUserEmailRepository
	logs     bytes.Buffer
}

func newEmailHandlerFixture(t *testing.T) *emailHandlerFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { client.Close() })
	ctrl := gomock.NewController(t)
	f := &emailHandlerFixture{
		sender: &stubSender{}, redis: mr, client: client,
		users:    mocks.NewMockUserRepository(ctrl),
		sessions: mocks.NewMockRefreshTokenRepository(ctrl),
		emails:   mocks.NewMockUserEmailRepository(ctrl),
	}
	f.EmailHandler = EmailHandler{
		EmailService: &service.EmailService{
			Users: f.users, Emails: f.emails, Sender: f.sender, Redis: client, PublicURL: "https://setly.test",
			Background: func(task func()) { task() },
			Pause:      func(context.Context, time.Duration) {},
		},
		ClientIP: func(*http.Request) string { return "203.0.113.1" },
	}
	hash, err := auth.HashPassword("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	f.users.EXPECT().FindUserByID(gomock.Any(), 1).Return(model.User{ID: 1, Username: "zoe", PasswordHash: hash}, nil).AnyTimes()
	log.SetOutput(&f.logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return f
}

var emailSessionIssuedAt = time.Now().Add(-time.Minute)

func callAsUser(next HandlerFunc, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	// Un en-tête Host choisi par l'appelant ne doit pas se retrouver dans le lien.
	req.Host = "pirate.test"
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, 1)
	ctx = context.WithValue(ctx, middleware.SessionIssuedAtKey, emailSessionIssuedAt)
	rec := httptest.NewRecorder()
	Wrap(next).ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

// Le frontend lit ces réponses telles quelles.
func TestEmailHandler_Responses(t *testing.T) {
	f := newEmailHandlerFixture(t)
	email, pending := "ancienne@exemple.test", "zoe@exemple.test"
	expect := func(name string, rec *httptest.ResponseRecorder, status int, body string) {
		t.Helper()
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != status || got != body {
			t.Errorf("%s: %d %s, attendu %d %s", name, rec.Code, got, status, body)
		}
	}

	f.emails.EXPECT().GetStatus(gomock.Any(), 1).Return(model.EmailStatus{}, nil)
	expect("aucun email", callAsUser(f.Get, ""), http.StatusOK, `{"email":null,"pending_email":null}`)
	f.emails.EXPECT().GetStatus(gomock.Any(), 1).Return(model.EmailStatus{Email: &email, Pending: &pending}, nil).Times(2)
	expect("deux emails", callAsUser(f.Get, ""), http.StatusOK, `{"email":"ancienne@exemple.test","pending_email":"zoe@exemple.test"}`)

	f.emails.EXPECT().SavePending(gomock.Any(), 1, gomock.Any(), emailSessionIssuedAt).Return(nil).Times(2)
	expect("ajout", callAsUser(f.Request, `{"email":"zoe@exemple.test","current_password":"Password123!"}`), http.StatusCreated, `{"sent":true}`)
	if !strings.Contains(f.sender.sent[0].Body, "\nhttps://setly.test/confirm-email#") || strings.Contains(f.sender.sent[0].Body, "pirate") {
		t.Errorf("message = %q", f.sender.sent[0].Body)
	}
	f.emails.EXPECT().RenewPending(gomock.Any(), 1, gomock.Any(), emailSessionIssuedAt).Return(nil)
	expect("renvoi", callAsUser(f.Resend, ""), http.StatusCreated, `{"sent":true}`)
	f.sender.err = mailer.ErrNotSent
	expect("envoi impossible", callAsUser(f.Request, `{"email":"zoe@exemple.test","current_password":"Password123!"}`), http.StatusCreated, `{"sent":false}`)

	f.emails.EXPECT().Remove(gomock.Any(), 1, emailSessionIssuedAt).Return(model.EmailChange{}, nil)
	expect("retrait", callAsUser(f.Remove, `{"current_password":"Password123!"}`), http.StatusNoContent, "")
	f.emails.EXPECT().Confirm(gomock.Any(), gomock.Any()).Return(model.EmailChange{}, nil)
	expect("confirmation", callAsUser(f.Confirm, `{"token":"T"}`), http.StatusNoContent, "")
}

// Une panne à chaque étape, avec des erreurs qui citent l'adresse comme le ferait
// PostgreSQL : rien de sensible dans le journal ni dans la réponse.
func TestEmailHandler_NothingSensitiveIsLogged(t *testing.T) {
	const email, token = "zoe@exemple.test", "TOKENSECRET"
	leaking := errors.New("échec pour " + email + " " + token)

	for name, send := range map[string]func(f *emailHandlerFixture) *httptest.ResponseRecorder{
		"enregistrement": func(f *emailHandlerFixture) *httptest.ResponseRecorder {
			f.emails.EXPECT().SavePending(gomock.Any(), 1, gomock.Any(), gomock.Any()).Return(leaking)
			return callAsUser(f.Request, `{"email":"`+email+`","current_password":"Password123!"}`)
		},
		"envoi": func(f *emailHandlerFixture) *httptest.ResponseRecorder {
			f.sender.err = mailer.ErrNotSent
			f.emails.EXPECT().SavePending(gomock.Any(), 1, gomock.Any(), gomock.Any()).Return(nil)
			return callAsUser(f.Request, `{"email":"`+email+`","current_password":"Password123!"}`)
		},
		"lecture": func(f *emailHandlerFixture) *httptest.ResponseRecorder {
			f.emails.EXPECT().GetStatus(gomock.Any(), 1).Return(model.EmailStatus{}, leaking)
			return callAsUser(f.Resend, "")
		},
		"confirmation": func(f *emailHandlerFixture) *httptest.ResponseRecorder {
			f.emails.EXPECT().Confirm(gomock.Any(), gomock.Any()).Return(model.EmailChange{}, leaking)
			return callAsUser(f.Confirm, `{"token":"`+token+`"}`)
		},
		"retrait": func(f *emailHandlerFixture) *httptest.ResponseRecorder {
			f.emails.EXPECT().Remove(gomock.Any(), 1, gomock.Any()).Return(model.EmailChange{}, leaking)
			return callAsUser(f.Remove, `{"current_password":"Password123!"}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newEmailHandlerFixture(t)
			rec := send(f)
			if f.logs.Len() == 0 {
				t.Error("panne non journalisée")
			}
			output := f.logs.String() + rec.Body.String()
			if len(f.sender.sent) > 0 {
				_, link, _ := strings.Cut(f.sender.sent[0].Body, "#")
				if sent, _, _ := strings.Cut(link, "\n"); strings.Contains(output, sent) {
					t.Error("le token envoyé est journalisé")
				}
			}
			if strings.Contains(output, email) || strings.Contains(output, token) {
				t.Errorf("fuite: %s", output)
			}
		})
	}
}

// Sinon, un lien valable permettrait de deviner des mots de passe sans blocage.
func TestEmailHandler_ConfirmDoesNotTouchLoginFailures(t *testing.T) {
	f := newEmailHandlerFixture(t)
	limiter := middleware.NewRateLimiter(true, f.client, nil)
	f.redis.Set("ratelimit:fail:203.0.113.1", "4")
	for _, result := range []error{nil, repository.ErrInvalidEmailToken, repository.ErrEmailTaken} {
		f.emails.EXPECT().Confirm(gomock.Any(), gomock.Any()).Return(model.EmailChange{}, result)
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"token":"T"}`))
		req.RemoteAddr = "203.0.113.1:1234"
		limiter.LimitMiddleware(Wrap(f.Confirm)).ServeHTTP(httptest.NewRecorder(), req)
		if failures, _ := f.redis.Get("ratelimit:fail:203.0.113.1"); failures != "4" {
			t.Errorf("%v: compteur d'échecs = %q, attendu 4", result, failures)
		}
	}
}

func TestUserHandler_SignupWithEmail(t *testing.T) {
	f := newEmailHandlerFixture(t)
	f.users.EXPECT().CreateUser(gomock.Any(), "zoe", gomock.Any()).Return(model.User{ID: 1, Username: "zoe"}, nil).AnyTimes()
	f.sessions.EXPECT().CreateUserSession(gomock.Any(), 1, gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	f.emails.EXPECT().SavePending(gomock.Any(), 1, gomock.Any(), gomock.Any()).Return(nil).Times(2)
	h := UserHandler{
		UserService: service.UserService{UserRepo: f.users, RefreshTokenRepo: f.sessions, JWTSecret: "secret", Email: f.EmailService},
		ClientIP:    func(r *http.Request) string { return r.Header.Get("X-Test-IP") },
	}
	signup := func(ip, email string) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"username":"zoe","password":"Password123!","email":"`+email+`"}`))
		req.Header.Set("X-Test-IP", ip)
		rec := httptest.NewRecorder()
		Wrap(h.Signup).ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Errorf("statut %d: %s", rec.Code, rec.Body)
		}
	}

	signup("203.0.113.1", "a@exemple.test")
	// La limite par IP porte sur celle du client : une autre IP n'est pas touchée.
	for _, key := range f.redis.Keys() {
		if strings.HasPrefix(key, "email:sends:ip:") {
			f.redis.Set(key, "20")
		}
	}
	signup("203.0.113.1", "b@exemple.test")
	signup("203.0.113.2", "c@exemple.test")
	if len(f.sender.sent) != 2 || f.sender.sent[0].To != "a@exemple.test" || f.sender.sent[1].To != "c@exemple.test" {
		t.Errorf("envois = %+v", f.sender.sent)
	}
}

func TestInfoHandler_HasEmail(t *testing.T) {
	f := newEmailHandlerFixture(t)
	infos := mocks.NewMockInfoRepository(gomock.NewController(t))
	hasEmail := false
	infos.EXPECT().GetUserByID(gomock.Any(), 1).DoAndReturn(func(context.Context, int) (model.User, error) {
		return model.User{ID: 1, Username: "zoe", HasEmail: hasEmail}, nil
	}).AnyTimes()
	infos.EXPECT().GetBandByID(gomock.Any(), 3).Return(model.Band{Name: "G"}, nil).AnyTimes()
	f.users.EXPECT().GetUserRoleInBand(gomock.Any(), 1, 3).Return("admin", nil).AnyTimes()

	get := func(enabled, withBand bool) string {
		h := InfoHandler{InfoRepo: infos, UserRepo: f.users, Cache: f.client, EmailEnabled: enabled}
		return strings.TrimSpace(callAsUser(func(w http.ResponseWriter, r *http.Request) error {
			if withBand {
				r = r.WithContext(context.WithValue(r.Context(), middleware.BandIDKey, 3))
			}
			return h.GetCurrentUserInfo(w, r)
		}, "").Body.String())
	}

	for name, withBand := range map[string]bool{"sans groupe": false, "avec groupe": true} {
		t.Run(name, func(t *testing.T) {
			// Le profil est mis en cache dès le premier appel : la valeur doit rester à jour.
			for _, hasEmail = range []bool{false, true, false} {
				if got, want := get(true, withBand), fmt.Sprintf(`"has_email":%v}`, hasEmail); !strings.HasSuffix(got, want) {
					t.Errorf("réponse = %s, attendu %s", got, want)
				}
			}
			if got := get(false, withBand); strings.Contains(got, "has_email") {
				t.Errorf("emails désactivés: %s", got)
			}
		})
	}
}
