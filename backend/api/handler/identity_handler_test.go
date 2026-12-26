package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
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
	"setlist/auth/oauth"
	"setlist/cache"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.uber.org/mock/gomock"
)

func TestMapIdentityError(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{fmt.Errorf("%w: panne", oauth.ErrUnavailable), http.StatusServiceUnavailable, apierror.ErrServiceUnavailable},
		{fmt.Errorf("%w: panne", cache.ErrUnavailable), http.StatusServiceUnavailable, apierror.ErrServiceUnavailable},
		{oauth.ErrInvalidIdentity, http.StatusUnauthorized, apierror.ErrGoogleAuthFailed},
		{service.ErrInvalidOAuthState, http.StatusBadRequest, apierror.ErrInvalidOAuthState},
		{service.ErrOAuthAccountMismatch, http.StatusForbidden, apierror.ErrForbidden},
		{service.ErrTooManyAttempts, http.StatusTooManyRequests, apierror.ErrRateLimited},
		{service.ErrWrongCurrentPassword, http.StatusUnauthorized, apierror.ErrWrongCurrentPassword},
		{service.ErrInvalidSignupToken, http.StatusBadRequest, apierror.ErrInvalidSignupToken},
		{repository.ErrIdentityTaken, http.StatusConflict, apierror.ErrIdentityTaken},
		{repository.ErrProviderAlreadyLinked, http.StatusConflict, apierror.ErrProviderAlreadyLinked},
		{repository.ErrSessionOutdated, http.StatusUnauthorized, apierror.ErrSessionOutdated},
		{repository.ErrLastLoginMethod, http.StatusConflict, apierror.ErrLastLoginMethod},
		{repository.ErrIdentityNotFound, http.StatusNotFound, apierror.ErrNotFound},
		{repository.ErrDuplicateUsername, http.StatusConflict, apierror.ErrUsernameTaken},
		{errors.New("db down"), http.StatusInternalServerError, apierror.ErrInternal},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			assertAppError(t, mapIdentityError(tc.err, "test"), tc.wantStatus, tc.wantCode)
		})
	}
}

type stubGoogle struct{}

func (stubGoogle) AuthCodeURL(_ context.Context, state, _, _ string) (string, error) {
	return "https://google.test/?state=" + state, nil
}

func (stubGoogle) Exchange(context.Context, string, string, string) (oauth.Identity, error) {
	return oauth.Identity{Subject: "sub", Name: "Zoé", Email: "zoe@exemple.test"}, nil
}

// Une connexion Google qui n'authentifie personne ne doit pas effacer le compteur
// d'échecs du login, sinon elle permettrait de deviner des mots de passe sans blocage.
func TestIdentityHandler_DoesNotResetLoginFailures(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	identities := mocks.NewMockUserIdentityRepository(gomock.NewController(t))
	identities.EXPECT().FindUserID(gomock.Any(), "google", "sub").Return(0, repository.ErrIdentityNotFound)
	h := IdentityHandler{IdentityService: service.IdentityService{Identities: identities, Google: stubGoogle{}, Redis: client}}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	limiter := middleware.NewRateLimiter(true, client, nil)
	post := func(next HandlerFunc, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.RemoteAddr = "203.0.113.1:1234"
		rec := httptest.NewRecorder()
		limiter.LimitMiddleware(Wrap(next)).ServeHTTP(rec, req)
		return rec
	}
	mr.Set("ratelimit:fail:203.0.113.1", "4")

	rec := post(h.StartGoogleLogin, "")
	var start service.OAuthStartResponse
	if err := json.NewDecoder(rec.Body).Decode(&start); err != nil || start.State == "" {
		t.Fatalf("départ: %d, %v", rec.Code, err)
	}
	rec = post(h.GoogleCallback, `{"code":"c","state":"`+start.State+`"}`)
	var signup service.SignupRequiredResponse
	if err := json.NewDecoder(rec.Body).Decode(&signup); err != nil || !signup.SignupRequired || signup.SuggestedUsername != "Zoe" {
		t.Fatalf("retour: %d, %+v, %v", rec.Code, signup, err)
	}

	if failures, _ := mr.Get("ratelimit:fail:203.0.113.1"); failures != "4" {
		t.Errorf("compteur d'échecs = %q, attendu 4", failures)
	}
	if strings.Contains(logs.String(), start.State) || strings.Contains(logs.String(), signup.SignupToken) {
		t.Error("un secret est journalisé")
	}
	if strings.Contains(logs.String(), "zoe@") {
		t.Error("l'email est journalisé")
	}
}

// Le frontend lit ces clés telles quelles : décoder dans nos structures ne verrait
// pas un renommage.
func TestIdentityHandler_JSONContract(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	ctrl := gomock.NewController(t)
	users := mocks.NewMockUserRepository(ctrl)
	sessions := mocks.NewMockRefreshTokenRepository(ctrl)
	identities := mocks.NewMockUserIdentityRepository(ctrl)
	h := IdentityHandler{IdentityService: service.IdentityService{
		Users:      service.UserService{UserRepo: users, RefreshTokenRepo: sessions, JWTSecret: "secret"},
		Identities: identities, Google: stubGoogle{}, Redis: client,
	}}

	users.EXPECT().FindUserByID(gomock.Any(), 1).Return(model.User{ID: 1}, nil).AnyTimes()
	users.EXPECT().FindBandsWithRoleByUserID(gomock.Any(), 1).Return([]model.BandWithRole{{ID: 7, IsDefault: true}}, nil)
	sessions.EXPECT().CreateUserSession(gomock.Any(), 1, gomock.Any(), gomock.Any()).Return(nil)
	email := "zoe@exemple.test"
	identities.EXPECT().ListByUserID(gomock.Any(), 1).Return([]model.UserIdentity{{Provider: "google", Email: &email}}, nil)
	gomock.InOrder(
		identities.EXPECT().FindUserID(gomock.Any(), "google", "sub").Return(0, repository.ErrIdentityNotFound),
		identities.EXPECT().FindUserID(gomock.Any(), "google", "sub").Return(1, nil),
	)

	call := func(next HandlerFunc, body string, wantStatus int, wantKeys ...string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, 1))
		rec := httptest.NewRecorder()
		Wrap(next).ServeHTTP(rec, req)
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("réponse illisible: %v", err)
		}
		keys := slices.Sorted(maps.Keys(got))
		slices.Sort(wantKeys)
		if rec.Code != wantStatus || !slices.Equal(keys, wantKeys) {
			t.Errorf("statut %d, clés %v ; attendu %d, %v", rec.Code, keys, wantStatus, wantKeys)
		}
		return got
	}
	callback := func(start map[string]any) string {
		return fmt.Sprintf(`{"code":"c","state":%q}`, start["state"])
	}

	start := call(h.StartGoogleLogin, "", 201, "authorization_url", "state")
	signup := call(h.GoogleCallback, callback(start), 201, "signup_required", "signup_token", "suggested_username")
	if signup["signup_required"] != true || signup["suggested_username"] != "Zoe" {
		t.Errorf("inscription = %v", signup)
	}
	start = call(h.StartGoogleLogin, "", 201, "authorization_url", "state")
	session := call(h.GoogleCallback, callback(start), 200, "token", "refresh_token", "bands", "default_band_id")
	if session["default_band_id"] != float64(7) {
		t.Errorf("groupe par défaut = %v", session["default_band_id"])
	}
	call(h.StartGoogleLink, `{"current_password":""}`, 201, "authorization_url", "state")

	methods := call(h.List, "", 200, "has_password", "identities")
	identity := methods["identities"].([]any)[0].(map[string]any)
	if keys := slices.Sorted(maps.Keys(identity)); !slices.Equal(keys, []string{"created_at", "email", "provider"}) {
		t.Errorf("clés d'une identité = %v", keys)
	}
	if methods["has_password"] != false || identity["email"] != email {
		t.Errorf("moyens de connexion = %v", methods)
	}
}

func TestIdentityHandler_LinkGoogle_SessionIssuedAt(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer client.Close()
	ctrl := gomock.NewController(t)
	users := mocks.NewMockUserRepository(ctrl)
	users.EXPECT().FindUserByID(gomock.Any(), 1).Return(model.User{ID: 1}, nil)
	identities := mocks.NewMockUserIdentityRepository(ctrl)
	h := IdentityHandler{IdentityService: service.IdentityService{
		Users: service.UserService{UserRepo: users}, Identities: identities, Google: stubGoogle{}, Redis: client,
	}}
	issuedAt := time.Now().Add(-time.Minute)
	identities.EXPECT().Link(gomock.Any(), 1, gomock.Any(), issuedAt).Return(repository.ErrSessionOutdated)

	post := func(next HandlerFunc, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		ctx := context.WithValue(req.Context(), middleware.UserIDKey, 1)
		req = req.WithContext(context.WithValue(ctx, middleware.SessionIssuedAtKey, issuedAt))
		rec := httptest.NewRecorder()
		Wrap(next).ServeHTTP(rec, req)
		return rec
	}
	var start service.OAuthStartResponse
	if err := json.NewDecoder(post(h.StartGoogleLink, "{}").Body).Decode(&start); err != nil {
		t.Fatal(err)
	}
	rec := post(h.LinkGoogle, `{"code":"c","state":"`+start.State+`"}`)
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != apierror.ErrSessionOutdated {
		t.Errorf("obtenu %d %s", rec.Code, rec.Body)
	}
}

// Le nom des champs reçus fait aussi partie du contrat.
func TestIdentityHandler_ReadsCurrentPassword(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	hash, err := auth.HashPassword("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	ctrl := gomock.NewController(t)
	users := mocks.NewMockUserRepository(ctrl)
	users.EXPECT().FindUserByID(gomock.Any(), 1).Return(model.User{ID: 1, PasswordHash: hash}, nil).AnyTimes()
	identities := mocks.NewMockUserIdentityRepository(ctrl)
	identities.EXPECT().Unlink(gomock.Any(), 1, "google", false).Return(nil) // une seule fois
	h := IdentityHandler{IdentityService: service.IdentityService{
		Users: service.UserService{UserRepo: users}, Identities: identities, Google: stubGoogle{}, Redis: client,
	}}

	for name, route := range map[string]struct {
		handler HandlerFunc
		success int
	}{"liaison": {h.StartGoogleLink, 201}, "déliaison": {h.UnlinkGoogle, 204}} {
		for password, want := range map[string]int{"faux": 401, "Password123!": route.success} {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"current_password":"`+password+`"}`))
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, 1))
			rec := httptest.NewRecorder()
			Wrap(route.handler).ServeHTTP(rec, req)
			if rec.Code != want {
				t.Errorf("%s avec %q: statut %d, attendu %d", name, password, rec.Code, want)
			}
		}
	}
}
