package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"setlist/api/apierror"
	"setlist/api/model"
	"setlist/api/repository/mocks"
	"setlist/api/service"
	"setlist/auth"

	"go.uber.org/mock/gomock"
)

const (
	patUserID    = 7
	ownBandID    = 1
	readToken    = "setly_read"
	writeToken   = "setly_write"
	brokenToken  = "setly_dbdown"
	revokedToken = "setly_revoked"
)

type fakeTokens struct{}

func (fakeTokens) Authenticate(_ context.Context, token string) (model.APIToken, error) {
	switch token {
	case readToken:
		return model.APIToken{ID: 1, UserID: patUserID, Scopes: []string{model.ScopeSongsRead}}, nil
	case writeToken:
		return model.APIToken{ID: 2, UserID: patUserID, Scopes: []string{model.ScopeSongsWrite}}, nil
	case brokenToken:
		return model.APIToken{}, errors.New("db down")
	}
	return model.APIToken{}, service.ErrInvalidAPIToken
}

func newPATUserRepo(t *testing.T, role string) *mocks.MockUserRepository {
	t.Helper()
	repo := mocks.NewMockUserRepository(gomock.NewController(t))
	repo.EXPECT().IsUserInBand(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, userID, bandID int) (bool, error) {
			return userID == patUserID && bandID == ownBandID, nil
		}).AnyTimes()
	repo.EXPECT().GetPasswordChangedAt(gomock.Any(), patUserID).Return(nil, nil).AnyTimes()
	repo.EXPECT().GetUserRoleInBand(gomock.Any(), patUserID, ownBandID).Return(role, nil).AnyTimes()
	return repo
}

func okHandler(reached *bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*reached = true
		w.WriteHeader(http.StatusOK)
	})
}

func call(h http.Handler, bearer, bandID string) (int, string) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	if bandID != "" {
		req.Header.Set("X-Band-ID", bandID)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var body struct {
		Code string `json:"code"`
	}
	json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body.Code
}

func TestPAT_BandRoute(t *testing.T) {
	var undeclared PATAccess
	songsRead := RequireScope(model.ScopeSongsRead)
	songsWrite := RequireScope(model.ScopeSongsWrite)

	tests := []struct {
		name       string
		access     PATAccess
		token      string
		band       string
		wantStatus int
		wantCode   string
	}{
		{"lecture avec songs:read", songsRead, readToken, "1", 200, ""},
		{"lecture avec songs:write", songsRead, writeToken, "1", 200, ""},
		{"écriture avec songs:write", songsWrite, writeToken, "1", 200, ""},
		{"écriture avec songs:read", songsWrite, readToken, "1", 403, apierror.ErrInsufficientScope},
		{"autre domaine", RequireScope(model.ScopeSetlistsRead), writeToken, "1", 403, apierror.ErrInsufficientScope},
		{"groupe d'un tiers", songsRead, readToken, "2", 403, apierror.ErrForbidden},
		{"groupe manquant", songsRead, readToken, "", 400, apierror.ErrInvalidRequest},
		{"route fermée aux PAT", DenyPAT, writeToken, "1", 403, apierror.ErrInsufficientScope},
		{"route sans déclaration", undeclared, writeToken, "1", 403, apierror.ErrInsufficientScope},
		{"scope vide", RequireScope(""), writeToken, "1", 403, apierror.ErrInsufficientScope},
		{"token invalide", songsRead, revokedToken, "1", 401, apierror.ErrUnauthorized},
		{"token invalide sur route fermée", DenyPAT, revokedToken, "1", 401, apierror.ErrUnauthorized},
		{"panne de base", songsRead, brokenToken, "1", 500, apierror.ErrInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reached bool
			h := JWTAuth(testJWTSecret, newPATUserRepo(t, "member"), NewPATAuth(fakeTokens{}, NewRateLimiter(false, nil, nil)))(tt.access, okHandler(&reached))

			status, code := call(h, tt.token, tt.band)
			if status != tt.wantStatus || code != tt.wantCode {
				t.Errorf("obtenu %d %q, attendu %d %q", status, code, tt.wantStatus, tt.wantCode)
			}
			if reached != (tt.wantStatus == 200) {
				t.Errorf("handler atteint = %v", reached)
			}
		})
	}
}

func TestPAT_UserOnlyRoute(t *testing.T) {
	bandsRead := RequireScope(model.ScopeBandsRead)
	tests := []struct {
		name       string
		access     PATAccess
		token      string
		wantStatus int
	}{
		{"scope présent", RequireScope(model.ScopeSongsRead), readToken, 200},
		{"scope manquant", bandsRead, readToken, 403},
		{"route fermée", DenyPAT, readToken, 403},
		{"token invalide sur route fermée", DenyPAT, revokedToken, 401},
		{"panne de base", bandsRead, brokenToken, 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var reached bool
			h := JWTAuthUserOnly(testJWTSecret, newPATUserRepo(t, "member"), NewPATAuth(fakeTokens{}, NewRateLimiter(false, nil, nil)))(tt.access, okHandler(&reached))
			if status, _ := call(h, tt.token, ""); status != tt.wantStatus {
				t.Errorf("statut = %d, attendu %d", status, tt.wantStatus)
			}
			if reached != (tt.wantStatus == 200) {
				t.Errorf("handler atteint = %v", reached)
			}
		})
	}
}

func TestPAT_SetsUserAndBandInContext(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Context().Value(UserIDKey); got != patUserID {
			t.Errorf("utilisateur = %v", got)
		}
		if got := r.Context().Value(BandIDKey); got != ownBandID {
			t.Errorf("groupe = %v", got)
		}
	})
	h := JWTAuth(testJWTSecret, newPATUserRepo(t, "member"), NewPATAuth(fakeTokens{}, NewRateLimiter(false, nil, nil)))(RequireScope(model.ScopeSongsRead), next)
	if status, _ := call(h, readToken, "1"); status != 200 {
		t.Fatalf("statut = %d", status)
	}
}

func TestPAT_AdminOnlyApplies(t *testing.T) {
	for role, want := range map[string]int{"member": 403, "admin": 200} {
		var reached bool
		repo := newPATUserRepo(t, role)
		h := JWTAuth(testJWTSecret, repo, NewPATAuth(fakeTokens{}, NewRateLimiter(false, nil, nil)))(
			RequireScope(model.ScopeSongsWrite), AdminOnly(repo)(okHandler(&reached)))
		if status, _ := call(h, writeToken, "1"); status != want || reached != (want == 200) {
			t.Errorf("rôle %s: statut %d (atteint %v), attendu %d", role, status, reached, want)
		}
	}
}

func TestJWT_IgnoresPATAccess(t *testing.T) {
	jwtToken, err := auth.GenerateJWT(testJWTSecret, patUserID)
	if err != nil {
		t.Fatal(err)
	}
	limiter, _ := newTestLimiter(t)
	pat := NewPATAuth(fakeTokens{}, limiter)

	var reached bool
	h := JWTAuth(testJWTSecret, newPATUserRepo(t, "member"), pat)(DenyPAT, okHandler(&reached))
	for i := 0; i < rateMaxInWindow*2; i++ {
		if status, _ := call(h, jwtToken, "1"); status != 200 {
			t.Fatalf("requête %d: statut %d", i+1, status)
		}
	}
	if status, code := call(h, jwtToken, "2"); status != 403 || code != apierror.ErrForbidden {
		t.Errorf("groupe d'un tiers: %d %q", status, code)
	}
}

func TestPAT_RateLimitIsPerToken(t *testing.T) {
	limiter, mr := newTestLimiter(t)
	var reached bool
	h := JWTAuthUserOnly(testJWTSecret, newPATUserRepo(t, "member"), NewPATAuth(fakeTokens{}, limiter))(
		RequireScope(model.ScopeSongsRead), okHandler(&reached))

	for i := 0; i < rateMaxInWindow; i++ {
		if status, _ := call(h, readToken, ""); status != 200 {
			t.Fatalf("requête %d: statut %d", i+1, status)
		}
	}

	mr.FastForward(rateWindow - 5*time.Second)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+readToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "5" {
		t.Errorf("attendu 429 avec Retry-After 5, obtenu %d (%q)", rec.Code, rec.Header().Get("Retry-After"))
	}

	if status, code := call(h, readToken, ""); status != 429 || code != apierror.ErrRateLimited {
		t.Errorf("obtenu %d %q, attendu 429 %q", status, code, apierror.ErrRateLimited)
	}

	if status, _ := call(h, writeToken, ""); status != 200 {
		t.Errorf("autre token touché par la limite: %d", status)
	}
	jwtToken, _ := auth.GenerateJWT(testJWTSecret, patUserID)
	if status, _ := call(h, jwtToken, ""); status != 200 {
		t.Errorf("session JWT touchée par la limite: %d", status)
	}

	mr.FastForward(rateWindow)
	if status, _ := call(h, readToken, ""); status != 200 {
		t.Errorf("après la fenêtre: %d", status)
	}
}

func TestPAT_RateLimitRecoversFromMissingExpiry(t *testing.T) {
	limiter, mr := newTestLimiter(t)
	mr.Set("ratelimit:pat:1", "50") // compteur resté sans expiration

	if retryAfter, exceeded := limiter.apiTokenRateExceeded(context.Background(), 1); !exceeded || retryAfter != int(rateWindow.Seconds()) {
		t.Errorf("la requête aurait dû être limitée pour toute la fenêtre: %v, %ds", exceeded, retryAfter)
	}
	mr.FastForward(rateWindow)
	if _, exceeded := limiter.apiTokenRateExceeded(context.Background(), 1); exceeded {
		t.Error("le token reste bloqué après la fenêtre")
	}
}

func TestPAT_FailOpenWhenRedisIsDown(t *testing.T) {
	limiter, mr := newTestLimiter(t)
	mr.Close()
	for name, l := range map[string]*RateLimiter{"injoignable": limiter, "absent": NewRateLimiter(true, nil, nil)} {
		var reached bool
		h := JWTAuthUserOnly(testJWTSecret, newPATUserRepo(t, "member"), NewPATAuth(fakeTokens{}, l))(
			RequireScope(model.ScopeSongsRead), okHandler(&reached))
		if status, _ := call(h, readToken, ""); status != 200 {
			t.Errorf("Redis %s: statut %d", name, status)
		}
	}
}
