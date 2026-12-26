package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"setlist/api/apierror"
	"setlist/api/repository/mocks"
	"setlist/auth"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"go.uber.org/mock/gomock"
)

const testJWTSecret = "testsecret"

// serveWithAuth runs the JWTAuthUserOnly middleware against a request carrying
// the given Authorization header and reports whether the wrapped handler was
// reached and the resulting HTTP status code.
func serveWithAuth(t *testing.T, authHeader string) (reached bool, status int) {
	t.Helper()

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	})

	users := mocks.NewMockUserRepository(gomock.NewController(t))
	users.EXPECT().GetPasswordChangedAt(gomock.Any(), 1).Return(nil, nil).AnyTimes()
	handler := JWTAuthUserOnly(testJWTSecret, users, PATAuth{})(DenyPAT, next)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)
	return reached, rec.Code
}

func TestValidateJWT_RejectsNoneAlgorithm(t *testing.T) {
	claims := auth.JWTClaims{
		UserID: 1,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims).
		SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("failed to forge none-alg token: %v", err)
	}

	reached, status := serveWithAuth(t, "Bearer "+token)

	if reached {
		t.Error("handler should not be reached with a none-alg token")
	}
	if status != http.StatusUnauthorized {
		t.Errorf("expected status %d, got %d", http.StatusUnauthorized, status)
	}
}

func TestValidateJWT_AcceptsValidHS256(t *testing.T) {
	token, err := auth.GenerateJWT(testJWTSecret, 1)
	if err != nil {
		t.Fatalf("failed to generate token: %v", err)
	}

	reached, status := serveWithAuth(t, "Bearer "+token)

	if !reached {
		t.Error("handler should be reached with a valid HS256 token")
	}
	if status != http.StatusOK {
		t.Errorf("expected status %d, got %d", http.StatusOK, status)
	}
}

func TestValidateJWT_RejectsWrongSecret(t *testing.T) {
	token, err := auth.GenerateJWT("a-different-secret", 1)
	if err != nil {
		t.Fatalf("failed to generate token: %v", err)
	}

	reached, status := serveWithAuth(t, "Bearer "+token)

	if reached {
		t.Error("handler should not be reached with a token signed by another secret")
	}
	if status != http.StatusUnauthorized {
		t.Errorf("expected status %d, got %d", http.StatusUnauthorized, status)
	}
}

func TestDenyPAT_RequiresCurrentSession(t *testing.T) {
	token, err := auth.GenerateJWT(testJWTSecret, patUserID)
	if err != nil {
		t.Fatal(err)
	}
	withoutDate, err := jwt.NewWithClaims(jwt.SigningMethodHS256, auth.JWTClaims{UserID: patUserID}).SignedString([]byte(testJWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	past, future := new(time.Now().Add(-time.Minute)), new(time.Now().Add(time.Minute))

	for name, tt := range map[string]struct {
		token      string
		changedAt  *time.Time
		err        error
		wantStatus int
		wantCode   string
	}{
		"jamais changé":            {token, nil, nil, 200, ""},
		"JWT postérieur":           {token, past, nil, 200, ""},
		"JWT antérieur":            {token, future, nil, 401, apierror.ErrSessionOutdated},
		"JWT sans date":            {withoutDate, past, nil, 401, apierror.ErrSessionOutdated},
		"compte supprimé":          {token, nil, pgx.ErrNoRows, 401, apierror.ErrUnauthorized},
		"base de données en panne": {token, nil, errors.New("db down"), 500, apierror.ErrInternal},
	} {
		t.Run(name, func(t *testing.T) {
			users := mocks.NewMockUserRepository(gomock.NewController(t))
			users.EXPECT().GetPasswordChangedAt(gomock.Any(), patUserID).Return(tt.changedAt, tt.err)
			var reached bool
			h := JWTAuthUserOnly(testJWTSecret, users, PATAuth{})(DenyPAT, okHandler(&reached))
			if status, code := call(h, tt.token, ""); status != tt.wantStatus || code != tt.wantCode || reached != (tt.wantStatus == 200) {
				t.Errorf("obtenu %d %q (atteint %v), attendu %d %q", status, code, reached, tt.wantStatus, tt.wantCode)
			}
		})
	}
}
