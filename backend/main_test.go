package main

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"setlist/api/apierror"
	"setlist/api/handler"
	"setlist/api/middleware"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/api/service"
	"setlist/auth"
	"setlist/auth/oauth"
	"setlist/config"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.uber.org/mock/gomock"
)

const (
	band     = "auth"
	userOnly = "authUserOnly"
)

// routePolicy est la protection attendue d'une route. Un scope vide signifie que
// la route refuse tous les tokens d'accès personnels. currentSession signifie qu'un JWT
// émis avant le dernier changement de mot de passe est refusé.
type routePolicy struct {
	authenticator  string
	admin          bool
	scope          string
	currentSession bool
}

var protectedRoutes = map[string]routePolicy{
	"PUT /api/user/password":           {userOnly, false, "", true},
	"GET /api/user/info":               {userOnly, false, model.ScopeBandsRead, false},
	"GET /api/user/bands":              {userOnly, false, model.ScopeBandsRead, false},
	"PUT /api/user/default-band":       {userOnly, false, "", true},
	"POST /api/user/api-tokens":        {userOnly, false, "", true},
	"GET /api/user/api-tokens":         {userOnly, false, "", true},
	"DELETE /api/user/api-tokens/{id}": {userOnly, false, "", true},

	"GET /api/user/identities":               {userOnly, false, "", true},
	"POST /api/user/identities/google/start": {userOnly, false, "", true},
	"POST /api/user/identities/google":       {userOnly, false, "", true},
	"DELETE /api/user/identities/google":     {userOnly, false, "", true},

	"GET /api/user/email":         {userOnly, false, "", true},
	"PUT /api/user/email":         {userOnly, false, "", true},
	"DELETE /api/user/email":      {userOnly, false, "", true},
	"POST /api/user/email/resend": {userOnly, false, "", true},

	"POST /api/bands":                               {userOnly, false, "", true},
	"GET /api/bands/{bandId}/members":               {band, false, model.ScopeBandsRead, false},
	"POST /api/bands/{bandId}/members":              {band, true, "", true},
	"PUT /api/bands/{bandId}/members/{userId}/role": {band, true, "", true},
	"DELETE /api/bands/{bandId}/members/{userId}":   {band, true, "", true},
	"DELETE /api/bands/{bandId}/members/me":         {userOnly, false, "", true},
	"POST /api/bands/{bandId}/invitations":          {band, true, "", true},
	"POST /api/invitations/{token}/accept":          {userOnly, false, "", true},

	"POST /api/setlist":                 {band, false, model.ScopeSetlistsWrite, false},
	"GET /api/setlist":                  {band, false, model.ScopeSetlistsRead, false},
	"GET /api/setlist/{id}":             {band, false, model.ScopeSetlistsRead, false},
	"PUT /api/setlist/{id}":             {band, false, model.ScopeSetlistsWrite, false},
	"DELETE /api/setlist/{id}":          {band, true, model.ScopeSetlistsWrite, false},
	"POST /api/setlist/{id}/duplicate":  {band, false, model.ScopeSetlistsWrite, false},
	"POST /api/setlist/{id}/items":      {band, false, model.ScopeSetlistsWrite, false},
	"PUT /api/setlist/{id}/items/order": {band, false, model.ScopeSetlistsWrite, false},
	"PUT /api/setlist/item/{itemId}":    {band, false, model.ScopeSetlistsWrite, false},
	"DELETE /api/setlist/item/{itemId}": {band, true, model.ScopeSetlistsWrite, false},

	"POST /api/song":        {band, false, model.ScopeSongsWrite, false},
	"GET /api/song":         {band, false, model.ScopeSongsRead, false},
	"GET /api/song/{id}":    {band, false, model.ScopeSongsRead, false},
	"PUT /api/song/{id}":    {band, false, model.ScopeSongsWrite, false},
	"DELETE /api/song/{id}": {band, true, model.ScopeSongsWrite, false},

	"POST /api/interlude":     {band, false, model.ScopeInterludesWrite, false},
	"GET /api/interlude":      {band, false, model.ScopeInterludesRead, false},
	"PUT /api/interlude/{id}": {band, false, model.ScopeInterludesWrite, false},
}

var publicRoutes = map[string]bool{
	"/api/auth/login":              true,
	"/api/auth/signup":             true,
	"/api/auth/refresh":            true,
	"/api/auth/logout":             true,
	"/api/health":                  true,
	"GET /api/invitations/{token}": true,

	"POST /api/auth/google/start":           true,
	"POST /api/auth/google/callback":        true,
	"POST /api/auth/google/complete-signup": true,
	"POST /api/auth/email/confirm":          true,
}

// adminOnly marque un handler enveloppé par le middleware admin.
type adminOnly struct{ http.Handler }

func TestRouter_RoutePolicy(t *testing.T) {
	type wrapping struct {
		authenticator string
		admin         bool
		access        middleware.PATAccess
	}
	var got wrapping
	record := func(authenticator string) middleware.Middleware {
		return func(access middleware.PATAccess, next http.Handler) http.Handler {
			_, admin := next.(adminOnly)
			return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				got = wrapping{authenticator, admin, access}
			})
		}
	}
	mux := newRouter(routerDeps{
		auth:         record(band),
		authUserOnly: record(userOnly),
		admin:        func(next http.Handler) http.Handler { return adminOnly{next} },
		rateLimiter:  middleware.NewRateLimiter(false, nil, nil),

		googleEnabled: true,
		emailEnabled:  true,
	})

	for route, policy := range protectedRoutes {
		method, path, _ := strings.Cut(route, " ")
		req := httptest.NewRequest(method, path, nil)
		if _, pattern := mux.Handler(req); pattern != route {
			t.Errorf("%s: servie par %q", route, pattern)
			continue
		}
		got = wrapping{}
		mux.ServeHTTP(httptest.NewRecorder(), req)
		if want := (wrapping{policy.authenticator, policy.admin, middleware.RequireScope(policy.scope)}); got != want {
			t.Errorf("%s: protection %+v, attendu %+v", route, got, want)
		}
	}
}

// Les vrais middlewares, avec la protection déclarée par chaque route : le compte 7 a
// changé de mot de passe entre l'émission des deux JWT.
func TestRouter_CurrentSessionPolicy(t *testing.T) {
	const secret = "testsecret"
	jwtToken := func() string {
		token, err := auth.GenerateJWT(secret, 7)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	before := jwtToken()
	time.Sleep(time.Millisecond)
	changedAt := time.Now().Truncate(time.Microsecond) // précision de PostgreSQL
	after := jwtToken()

	users := mocks.NewMockUserRepository(gomock.NewController(t))
	users.EXPECT().IsUserInBand(gomock.Any(), 7, 1).Return(true, nil).AnyTimes()
	reads := 0
	users.EXPECT().GetPasswordChangedAt(gomock.Any(), 7).DoAndReturn(func(context.Context, int) (*time.Time, error) {
		reads++
		return &changedAt, nil
	}).AnyTimes()

	reached := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	stopAt := func(authenticate middleware.Middleware) middleware.Middleware {
		return func(access middleware.PATAccess, _ http.Handler) http.Handler { return authenticate(access, reached) }
	}
	mux := newRouter(routerDeps{
		auth:          stopAt(middleware.JWTAuth(secret, users, middleware.PATAuth{})),
		authUserOnly:  stopAt(middleware.JWTAuthUserOnly(secret, users, middleware.PATAuth{})),
		admin:         func(next http.Handler) http.Handler { return next },
		rateLimiter:   middleware.NewRateLimiter(false, nil, nil),
		googleEnabled: true,
		emailEnabled:  true,
	})

	for route, policy := range protectedRoutes {
		method, path, _ := strings.Cut(route, " ")
		send := func(token string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-Band-ID", "1")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			return rec
		}

		reads = 0
		rec := send(before)
		refused := rec.Code == http.StatusUnauthorized && strings.Contains(rec.Body.String(), apierror.ErrSessionOutdated)
		if refused != policy.currentSession || (!refused && rec.Code != http.StatusNoContent) {
			t.Errorf("%s: ancien JWT, statut %d %s", route, rec.Code, rec.Body)
		}
		if rec := send(after); rec.Code != http.StatusNoContent {
			t.Errorf("%s: JWT de la nouvelle session, statut %d %s", route, rec.Code, rec.Body)
		}
		wantReads := 0
		if policy.currentSession {
			wantReads = 2
		}
		if reads != wantReads {
			t.Errorf("%s: %d lectures en base pour 2 requêtes, attendu %d", route, reads, wantReads)
		}
	}
}

// Une route ajoutée dans main.go doit apparaître dans l'une des deux tables.
func TestRouter_EveryRouteIsListed(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, match := range regexp.MustCompile(`mux\.Handle(?:Func)?\("([^"]+)"`).FindAllStringSubmatch(string(source), -1) {
		route := match[1]
		if _, protected := protectedRoutes[route]; !protected && !publicRoutes[route] {
			t.Errorf("route %q absente de protectedRoutes et de publicRoutes", route)
		}
	}
}

func TestRouter_OptionalFeaturesDisabled(t *testing.T) {
	pass := func(_ middleware.PATAccess, next http.Handler) http.Handler { return next }
	mux := newRouter(routerDeps{
		auth:         pass,
		authUserOnly: pass,
		admin:        func(next http.Handler) http.Handler { return next },
		rateLimiter:  middleware.NewRateLimiter(false, nil, nil),
	})
	for _, route := range []string{
		"POST /api/auth/google/start",
		"POST /api/auth/google/callback",
		"POST /api/auth/google/complete-signup",
		"POST /api/user/identities/google/start",
		"POST /api/user/identities/google",
		"DELETE /api/user/identities/google",
		"GET /api/user/email",
		"PUT /api/user/email",
		"DELETE /api/user/email",
		"POST /api/user/email/resend",
		"POST /api/auth/email/confirm",
	} {
		method, path, _ := strings.Cut(route, " ")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: statut %d, attendu 404", route, rec.Code)
		}
	}
}

type stubGoogle struct{}

func (stubGoogle) AuthCodeURL(context.Context, string, string, string) (string, error) {
	return "https://google.test/", nil
}

func (stubGoogle) Exchange(context.Context, string, string, string) (oauth.Identity, error) {
	return oauth.Identity{}, oauth.ErrInvalidIdentity
}

func TestRouter_OptionalPublicRoutesAreRateLimited(t *testing.T) {
	for _, path := range []string{
		"/api/auth/google/start",
		"/api/auth/google/callback",
		"/api/auth/google/complete-signup",
		"/api/auth/email/confirm",
	} {
		t.Run(path, func(t *testing.T) {
			client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			defer client.Close()
			pass := func(_ middleware.PATAccess, next http.Handler) http.Handler { return next }
			emails := mocks.NewMockUserEmailRepository(gomock.NewController(t))
			emails.EXPECT().Confirm(gomock.Any(), gomock.Any()).Return(model.EmailChange{}, repository.ErrInvalidEmailToken).AnyTimes()
			mux := newRouter(routerDeps{
				auth:            pass,
				authUserOnly:    pass,
				admin:           func(next http.Handler) http.Handler { return next },
				rateLimiter:     middleware.NewRateLimiter(true, client, nil),
				identityHandler: handler.IdentityHandler{IdentityService: service.IdentityService{Google: stubGoogle{}, Redis: client}},
				googleEnabled:   true,
				emailHandler:    handler.EmailHandler{EmailService: &service.EmailService{Emails: emails}},
				emailEnabled:    true,
			})
			for i := 1; i <= 6; i++ {
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))
				if limited := rec.Code == http.StatusTooManyRequests; limited != (i == 6) {
					t.Fatalf("requête %d: statut %d", i, rec.Code)
				}
			}
		})
	}
}

func TestNewEmailService(t *testing.T) {
	complete := config.Config{
		SMTPHost: "smtp.exemple.test", SMTPPort: "587", SMTPUsername: "identifiant-smtp", SMTPPassword: "secret-smtp",
		SMTPFrom: "Setly <setly@exemple.test>", PublicURL: "https://setly.test/",
	}
	if s := newEmailService(complete, service.EmailService{}); s == nil || s.Sender == nil || s.PublicURL != "https://setly.test" {
		t.Errorf("configuration complète: %+v", s)
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	for name, breakIt := range map[string]func(*config.Config){
		"incomplète":            func(c *config.Config) { c.SMTPPassword = "" },
		"port invalide":         func(c *config.Config) { c.SMTPPort = "identifiant-smtp" },
		"expéditeur invalide":   func(c *config.Config) { c.SMTPFrom = "secret-smtp" },
		"adresse sans schéma":   func(c *config.Config) { c.PublicURL = "setly.test" },
		"adresse avec identité": func(c *config.Config) { c.PublicURL = "https://secret-smtp@setly.test" },
	} {
		cfg := complete
		breakIt(&cfg)
		logs.Reset()
		if s := newEmailService(cfg, service.EmailService{}); s != nil {
			t.Errorf("%s: activé", name)
		}
		if logs.Len() == 0 || strings.Contains(logs.String(), "secret-smtp") || strings.Contains(logs.String(), "identifiant-smtp") {
			t.Errorf("%s: journal = %q", name, logs.String())
		}
	}
}
