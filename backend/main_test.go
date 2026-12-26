package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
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
	"setlist/mailer"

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

	"GET /api/user/invitations":              {userOnly, false, "", true},
	"POST /api/user/invitations/{id}/accept": {userOnly, false, "", true},
	"DELETE /api/user/invitations/{id}":      {userOnly, false, "", true},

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

	"GET /api/bands/{bandId}/member-invitations":         {band, true, "", true},
	"DELETE /api/bands/{bandId}/member-invitations/{id}": {band, true, "", true},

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
	"GET /api/features":            true,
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
			req := httptest.NewRequest(method, strings.ReplaceAll(path, "{bandId}", "1"), nil)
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

func TestSMTPConfig(t *testing.T) {
	got := smtpConfig(config.Config{SMTPHost: "h", SMTPPort: "p", SMTPUsername: "identifiant", SMTPPassword: "secret", SMTPFrom: "f"})
	if want := (mailer.SMTPConfig{Host: "h", Port: "p", Username: "identifiant", Password: "secret", From: "f"}); got != want {
		t.Errorf("configuration = %+v, attendu %+v", got, want)
	}
}

type appFixture struct {
	*http.ServeMux
	redis             *miniredis.Miniredis
	users             *mocks.MockUserRepository
	sessions          *mocks.MockRefreshTokenRepository
	emails            *mocks.MockUserEmailRepository
	memberInvitations *mocks.MockMemberInvitationRepository
}

// newAppFixture câble la vraie application. Le port 1 n'écoute pas : aucun email ne part.
func newAppFixture(t *testing.T, smtpPort string) appFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { client.Close() })
	ctrl := gomock.NewController(t)
	f := appFixture{
		redis: mr, users: mocks.NewMockUserRepository(ctrl),
		sessions: mocks.NewMockRefreshTokenRepository(ctrl), emails: mocks.NewMockUserEmailRepository(ctrl),
		memberInvitations: mocks.NewMockMemberInvitationRepository(ctrl),
	}
	f.ServeMux = newApp(config.Config{
		JWTSecret: "secret", TrustedProxies: "10.0.0.0/8",
		SMTPHost: "127.0.0.1", SMTPPort: smtpPort, SMTPUsername: "u", SMTPPassword: "p", SMTPFrom: "setly@exemple.test",
		PublicURL: "https://setly.test",
	}, client, repositories{users: f.users, refreshTokens: f.sessions, emails: f.emails, memberInvitations: f.memberInvitations})
	return f
}

func (f appFixture) send(method, path, body, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	return rec
}

func ipCounter(ip string) string {
	return fmt.Sprintf("email:sends:ip:%x", sha256.Sum256([]byte(ip)))
}

func TestApp_SignupRequestsEmailConfirmation(t *testing.T) {
	f := newAppFixture(t, "1")
	f.users.EXPECT().CreateUser(gomock.Any(), "zoe", gomock.Any()).Return(model.User{ID: 7, Username: "zoe"}, nil)
	f.sessions.EXPECT().CreateUserSession(gomock.Any(), 7, gomock.Any(), gomock.Any()).Return(nil)
	saved := make(chan string, 1)
	f.emails.EXPECT().SavePending(gomock.Any(), 7, gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, _ int, pending model.EmailConfirmation, _ time.Time) error {
			saved <- pending.Email
			return errors.New("arrêt avant l'envoi")
		})

	if rec := f.send("POST", "/api/auth/signup", `{"username":"zoe","password":"Password123!","email":"zoe@exemple.test"}`, ""); rec.Code != http.StatusCreated {
		t.Fatalf("statut %d: %s", rec.Code, rec.Body)
	}
	select {
	case email := <-saved:
		if email != "zoe@exemple.test" {
			t.Errorf("email = %q", email)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("l'email de l'inscription est perdu")
	}
	if count, err := f.redis.Get(ipCounter("203.0.113.9")); err != nil || count != "1" {
		t.Errorf("envois de l'IP du client = %q, %v ; clés %v", count, err, f.redis.Keys())
	}
}

func TestApp_EmailRequestIsLimitedByClientIP(t *testing.T) {
	f := newAppFixture(t, "1")
	f.users.EXPECT().GetPasswordChangedAt(gomock.Any(), 7).Return(nil, nil).AnyTimes()
	f.users.EXPECT().FindUserByID(gomock.Any(), 7).Return(model.User{ID: 7, Username: "zoe"}, nil).AnyTimes()
	token, err := auth.GenerateJWT("secret", 7)
	if err != nil {
		t.Fatal(err)
	}
	f.redis.Set(ipCounter("203.0.113.9"), "20")
	if rec := f.send("PUT", "/api/user/email", `{"email":"zoe@exemple.test"}`, token); rec.Code != http.StatusTooManyRequests {
		t.Errorf("statut %d: %s", rec.Code, rec.Body)
	}
}

func TestApp_InvitingExistingAccountCreatesInvitation(t *testing.T) {
	f := newAppFixture(t, "1")
	f.users.EXPECT().GetPasswordChangedAt(gomock.Any(), 7).Return(nil, nil)
	f.users.EXPECT().IsUserInBand(gomock.Any(), 7, 1).Return(true, nil)
	f.users.EXPECT().GetUserRoleInBand(gomock.Any(), 7, 1).Return("admin", nil)
	f.users.EXPECT().FindUserByUsername(gomock.Any(), "zoe").Return(model.User{ID: 9, Username: "zoe"}, nil)
	f.users.EXPECT().IsUserInBand(gomock.Any(), 9, 1).Return(false, nil)
	f.memberInvitations.EXPECT().Create(gomock.Any(), 1, 9, 7).Return(nil)
	token, err := auth.GenerateJWT("secret", 7)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/bands/1/members", strings.NewReader(`{"username":"zoe"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Band-ID", "1")
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Errorf("statut %d: %s", rec.Code, rec.Body)
	}
}

// Le compteur d'essais a besoin de Redis : sans ce câblage, tout changement échouerait.
func TestApp_PasswordChangeCountsAttempts(t *testing.T) {
	f := newAppFixture(t, "1")
	hash, err := auth.HashPassword("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.GenerateJWT("secret", 7)
	if err != nil {
		t.Fatal(err)
	}
	f.users.EXPECT().GetPasswordChangedAt(gomock.Any(), 7).Return(nil, nil)
	f.users.EXPECT().FindUserByID(gomock.Any(), 7).Return(model.User{ID: 7, PasswordHash: hash}, nil)
	if rec := f.send("PUT", "/api/user/password", `{"current_password":"faux","new_password":"NewPassword123!"}`, token); rec.Code != http.StatusUnauthorized {
		t.Errorf("statut %d: %s", rec.Code, rec.Body)
	}
}

func TestApp_FeaturesFollowRealConfiguration(t *testing.T) {
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	for port, want := range map[string]string{"587": `{"email":true}`, "invalide": `{"email":false}`} {
		f := newAppFixture(t, port)
		if rec := f.send("GET", "/api/features", "", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("port %s: %d %s, attendu %s", port, rec.Code, rec.Body, want)
		}
		if rec := f.send("POST", "/api/auth/email/confirm", "x", ""); (rec.Code == http.StatusNotFound) != (port == "invalide") {
			t.Errorf("port %s: confirmation, statut %d", port, rec.Code)
		}
	}
}

type fakeCleaner struct {
	name string
	done *[]string
}

func (c fakeCleaner) clean() error {
	*c.done = append(*c.done, c.name)
	return errors.New("panne") // ne doit pas arrêter les suivants
}
func (c fakeCleaner) CleanExpiredTokens(context.Context) error      { return c.clean() }
func (c fakeCleaner) CleanExpiredInvitations(context.Context) error { return c.clean() }
func (c fakeCleaner) CleanExpired(context.Context) error            { return c.clean() }

func TestCleanExpired(t *testing.T) {
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	var done []string
	cleanExpired(context.Background(), fakeCleaner{"sessions", &done}, fakeCleaner{"invitations", &done}, fakeCleaner{"emails", &done})
	if want := []string{"sessions", "invitations", "emails"}; !slices.Equal(done, want) {
		t.Errorf("nettoyages = %v, attendu %v", done, want)
	}
}
