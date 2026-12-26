package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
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
	"setlist/internal/passkeytest"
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

	"POST /api/user/identities/google/confirm/start": {userOnly, false, "", true},
	"POST /api/user/identities/google/confirm":       {userOnly, false, "", true},

	"GET /api/user/email":         {userOnly, false, "", true},
	"PUT /api/user/email":         {userOnly, false, "", true},
	"DELETE /api/user/email":      {userOnly, false, "", true},
	"POST /api/user/email/resend": {userOnly, false, "", true},

	"GET /api/user/passkeys":                  {userOnly, false, "", true},
	"POST /api/user/passkeys/register/begin":  {userOnly, false, "", true},
	"POST /api/user/passkeys/register/finish": {userOnly, false, "", true},
	"PATCH /api/user/passkeys/{id}":           {userOnly, false, "", true},
	"DELETE /api/user/passkeys/{id}":          {userOnly, false, "", true},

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
	"/api/auth/login":                true,
	"/api/auth/signup":               true,
	"/api/auth/refresh":              true,
	"/api/auth/logout":               true,
	"/api/health":                    true,
	"POST /api/auth/password/forgot": true,
	"POST /api/auth/password/reset":  true,
	"GET /api/features":              true,
	"GET /api/invitations/{token}":   true,

	"POST /api/auth/google/start":           true,
	"POST /api/auth/google/callback":        true,
	"POST /api/auth/google/complete-signup": true,
	"POST /api/auth/email/confirm":          true,
	"POST /api/auth/passkey/begin":          true,
	"POST /api/auth/passkey/finish":         true,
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

		googleEnabled:  true,
		emailEnabled:   true,
		passkeyEnabled: true,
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
		auth:           stopAt(middleware.JWTAuth(secret, users, middleware.PATAuth{})),
		authUserOnly:   stopAt(middleware.JWTAuthUserOnly(secret, users, middleware.PATAuth{})),
		admin:          func(next http.Handler) http.Handler { return next },
		rateLimiter:    middleware.NewRateLimiter(false, nil, nil),
		googleEnabled:  true,
		emailEnabled:   true,
		passkeyEnabled: true,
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
		"POST /api/auth/passkey/begin",
		"POST /api/auth/passkey/finish",
		"GET /api/user/passkeys",
		"POST /api/user/passkeys/register/begin",
		"POST /api/user/passkeys/register/finish",
		"PATCH /api/user/passkeys/1",
		"DELETE /api/user/passkeys/1",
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
		"/api/auth/passkey/begin",
		"/api/auth/passkey/finish",
	} {
		t.Run(path, func(t *testing.T) {
			client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			defer client.Close()
			pass := func(_ middleware.PATAccess, next http.Handler) http.Handler { return next }
			emails := mocks.NewMockUserEmailRepository(gomock.NewController(t))
			emails.EXPECT().Confirm(gomock.Any(), gomock.Any()).Return(model.EmailChange{}, repository.ErrInvalidEmailToken).AnyTimes()
			relyingParty, err := service.NewRelyingParty("setly.test", "https://setly.test", "Setly")
			if err != nil {
				t.Fatal(err)
			}
			mux := newRouter(routerDeps{
				auth:            pass,
				authUserOnly:    pass,
				admin:           func(next http.Handler) http.Handler { return next },
				rateLimiter:     middleware.NewRateLimiter(true, client, nil),
				identityHandler: handler.IdentityHandler{IdentityService: service.IdentityService{Google: stubGoogle{}, Redis: client}},
				googleEnabled:   true,
				emailHandler:    handler.EmailHandler{EmailService: &service.EmailService{Emails: emails}},
				emailEnabled:    true,
				passkeyHandler:  handler.PasskeyHandler{PasskeyService: &service.PasskeyService{RelyingParty: relyingParty, Redis: client}},
				passkeyEnabled:  true,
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

// Ouvrir la page de connexion demande un challenge : plusieurs personnes derrière la même IP
// doivent encore pouvoir se connecter.
func TestRouter_PasskeyBeginDoesNotUseUpLogins(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer client.Close()
	relyingParty, err := service.NewRelyingParty("setly.test", "https://setly.test", "Setly")
	if err != nil {
		t.Fatal(err)
	}
	pass := func(_ middleware.PATAccess, next http.Handler) http.Handler { return next }
	mux := newRouter(routerDeps{
		auth:           pass,
		authUserOnly:   pass,
		admin:          func(next http.Handler) http.Handler { return next },
		rateLimiter:    middleware.NewRateLimiter(true, client, nil),
		passkeyHandler: handler.PasskeyHandler{PasskeyService: &service.PasskeyService{RelyingParty: relyingParty, Redis: client}},
		passkeyEnabled: true,
	})
	send := func(path string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))
		return rec.Code
	}
	for range 6 {
		send("/api/auth/passkey/begin")
	}
	if code := send("/api/auth/passkey/begin"); code != http.StatusTooManyRequests {
		t.Errorf("begin sans limite: statut %d", code)
	}
	if code := send("/api/auth/passkey/finish"); code != http.StatusUnauthorized {
		t.Errorf("connexion après des ouvertures de page: statut %d, attendu 401", code)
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

func TestNewPasskeyService(t *testing.T) {
	complete := config.Config{WebAuthnRPID: "setly.test", WebAuthnRPOrigins: "https://setly.test", WebAuthnRPName: "Setly"}
	if s := newPasskeyService(complete, service.PasskeyService{GoogleEnabled: true}); s == nil || s.RelyingParty == nil || !s.GoogleEnabled {
		t.Errorf("configuration complète: %+v", s)
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	for name, c := range map[string]struct {
		breakIt func(*config.Config)
		isError bool
	}{
		"absente":           {func(c *config.Config) { *c = config.Config{} }, false},
		"sans domaine":      {func(c *config.Config) { c.WebAuthnRPID = "" }, true},
		"sans origine":      {func(c *config.Config) { c.WebAuthnRPOrigins = "" }, true},
		"sans nom":          {func(c *config.Config) { c.WebAuthnRPName = "" }, true},
		"domaine invalide":  {func(c *config.Config) { c.WebAuthnRPID = "https://setly.test" }, true},
		"origine étrangère": {func(c *config.Config) { c.WebAuthnRPOrigins = "https://autre.test" }, true},
	} {
		cfg := complete
		c.breakIt(&cfg)
		logs.Reset()
		if s := newPasskeyService(cfg, service.PasskeyService{}); s != nil {
			t.Errorf("%s: activées", name)
		}
		if !strings.Contains(logs.String(), "passkeys désactivées") || strings.Contains(logs.String(), "[ERROR]") != c.isError {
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
	passkeys          *mocks.MockUserPasskeyRepository
	passwordResets    *mocks.MockPasswordResetRepository
}

// newAppFixture câble la vraie application. Le port 1 n'écoute pas : aucun email ne part.
func newAppFixture(t *testing.T, smtpPort string, configure ...func(*config.Config)) appFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { client.Close() })
	ctrl := gomock.NewController(t)
	f := appFixture{
		redis: mr, users: mocks.NewMockUserRepository(ctrl),
		sessions: mocks.NewMockRefreshTokenRepository(ctrl), emails: mocks.NewMockUserEmailRepository(ctrl),
		memberInvitations: mocks.NewMockMemberInvitationRepository(ctrl),
		passkeys:          mocks.NewMockUserPasskeyRepository(ctrl),
		passwordResets:    mocks.NewMockPasswordResetRepository(ctrl),
	}
	cfg := config.Config{
		JWTSecret: "secret", TrustedProxies: "10.0.0.0/8",
		SMTPHost: "127.0.0.1", SMTPPort: smtpPort, SMTPUsername: "u", SMTPPassword: "p", SMTPFrom: "setly@exemple.test",
		PublicURL:    "https://setly.test",
		WebAuthnRPID: "setly.test", WebAuthnRPOrigins: "https://setly.test", WebAuthnRPName: "Setly",
	}
	for _, c := range configure {
		c(&cfg)
	}
	f.ServeMux = newApp(cfg, client, repositories{users: f.users, refreshTokens: f.sessions, emails: f.emails, passkeys: f.passkeys, memberInvitations: f.memberInvitations, passwordResets: f.passwordResets})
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
	hash, err := auth.HashPassword("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	f.users.EXPECT().GetPasswordChangedAt(gomock.Any(), 7).Return(nil, nil).AnyTimes()
	f.users.EXPECT().FindUserByID(gomock.Any(), 7).Return(model.User{ID: 7, Username: "zoe", PasswordHash: hash}, nil).AnyTimes()
	token, err := auth.GenerateJWT("secret", 7)
	if err != nil {
		t.Fatal(err)
	}
	f.redis.Set(ipCounter("203.0.113.9"), "20")
	if rec := f.send("PUT", "/api/user/email", `{"email":"zoe@exemple.test","current_password":"Password123!"}`, token); rec.Code != http.StatusTooManyRequests {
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
	for port, want := range map[string]string{"587": `{"email":true,"passkey":true}`, "invalide": `{"email":false,"passkey":true}`} {
		f := newAppFixture(t, port)
		if rec := f.send("GET", "/api/features", "", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
			t.Errorf("port %s: %d %s, attendu %s", port, rec.Code, rec.Body, want)
		}
		if rec := f.send("POST", "/api/auth/email/confirm", "x", ""); (rec.Code == http.StatusNotFound) != (port == "invalide") {
			t.Errorf("port %s: confirmation, statut %d", port, rec.Code)
		}
	}
}

func TestApp_InvalidPasskeyConfigurationDisablesThem(t *testing.T) {
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	f := newAppFixture(t, "587", func(c *config.Config) { c.WebAuthnRPOrigins = "https://autre.test" })
	if rec := f.send("GET", "/api/features", "", ""); strings.TrimSpace(rec.Body.String()) != `{"email":true,"passkey":false}` {
		t.Errorf("fonctions = %s", rec.Body)
	}
	if rec := f.send("POST", "/api/auth/passkey/begin", "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("statut %d", rec.Code)
	}
	// La connexion par mot de passe ne dépend pas des passkeys.
	f.users.EXPECT().FindUserByUsername(gomock.Any(), "zoe").Return(model.User{}, sql.ErrNoRows)
	if rec := f.send("POST", "/api/auth/login", `{"username":"zoe","password":"x"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("connexion par mot de passe: statut %d", rec.Code)
	}
}

// Parcours complet à travers la vraie application : ajout, puis connexion sans nom
// d'utilisateur, avec la même réponse que la connexion par mot de passe.
func TestApp_PasskeyRegistrationAndLogin(t *testing.T) {
	f := newAppFixture(t, "1", func(c *config.Config) { c.RateLimitEnabled = true })
	const failures = "ratelimit:fail:203.0.113.9"
	hash, err := auth.HashPassword("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	token, err := auth.GenerateJWT("secret", 7)
	if err != nil {
		t.Fatal(err)
	}
	account := model.User{ID: 7, Username: "zoe", PasswordHash: hash}
	bands := []model.BandWithRole{{ID: 3, Name: "A", IsDefault: true}}
	f.users.EXPECT().GetPasswordChangedAt(gomock.Any(), 7).Return(nil, nil).AnyTimes()
	f.users.EXPECT().FindUserByID(gomock.Any(), 7).Return(account, nil).AnyTimes()
	f.users.EXPECT().FindUserByUsername(gomock.Any(), "zoe").Return(account, nil)
	f.users.EXPECT().FindBandsWithRoleByUserID(gomock.Any(), 7).Return(bands, nil).Times(2)
	f.sessions.EXPECT().CreatePasswordSession(gomock.Any(), 7, hash, gomock.Any(), gomock.Any()).Return(nil)
	f.sessions.EXPECT().CreateUserSession(gomock.Any(), 7, gomock.Any(), gomock.Any()).Return(nil)

	var handle []byte
	var saved model.Passkey
	f.passkeys.EXPECT().EnsureUserHandle(gomock.Any(), 7, gomock.Any()).DoAndReturn(func(_ context.Context, _ int, candidate []byte) ([]byte, error) {
		handle = candidate
		return candidate, nil
	})
	f.passkeys.EXPECT().ListByUserID(gomock.Any(), 7).Return(nil, nil)
	f.passkeys.EXPECT().Create(gomock.Any(), 7, gomock.Any(), 10, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ int, passkey model.Passkey, _ int, issuedAt time.Time) (model.Passkey, error) {
			if issuedAt.IsZero() {
				t.Error("date de la session perdue")
			}
			passkey.ID, passkey.CreatedAt = 9, time.Now()
			saved = passkey
			return passkey, nil
		})
	f.passkeys.EXPECT().FindOwner(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, []byte) (model.PasskeyOwner, error) {
		return model.PasskeyOwner{UserID: 7, UserHandle: handle, Passkey: saved}, nil
	})
	f.passkeys.EXPECT().RecordUse(gomock.Any(), 9, uint32(2), false).Return(nil)

	device := passkeytest.New(t, "https://setly.test")
	begin := func(path, body, token string) (request struct {
		Token   string          `json:"token"`
		Options json.RawMessage `json:"options"`
	}) {
		rec := f.send("POST", path, body, token)
		if err := json.Unmarshal(rec.Body.Bytes(), &request); err != nil || rec.Code != http.StatusCreated || request.Token == "" ||
			rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: statut %d, %v", path, rec.Code, err)
		}
		return request
	}
	finish := func(path, challenge string, credential json.RawMessage, token string) *httptest.ResponseRecorder {
		body, err := json.Marshal(service.PasskeyResponsePayload{Token: challenge, Credential: credential})
		if err != nil {
			t.Fatal(err)
		}
		return f.send("POST", path, string(body), token)
	}

	add := begin("/api/user/passkeys/register/begin", `{"name":"iPhone","current_password":"Password123!"}`, token)
	rec := finish("/api/user/passkeys/register/finish", add.Token, device.Create(add.Options), token)
	var fields map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("ajout: %d %s", rec.Code, rec.Body)
	}
	if keys := slices.Sorted(maps.Keys(fields)); !slices.Equal(keys, []string{"created_at", "id", "last_used_at", "name"}) {
		t.Errorf("champs de la passkey = %v", keys)
	}

	f.redis.Set(failures, "4")
	login := begin("/api/auth/passkey/begin", "", "")
	if count, _ := f.redis.Get(failures); count != "4" {
		t.Errorf("échecs de l'IP après une simple demande = %q, attendu 4", count)
	}
	device.SignCount = 2
	rec = finish("/api/auth/passkey/finish", login.Token, device.Get(login.Options), "")
	byPassword := f.send("POST", "/api/auth/login", `{"username":"zoe","password":"Password123!"}`, "")
	if rec.Code != http.StatusOK || byPassword.Code != http.StatusOK {
		t.Fatalf("connexions: %d %s, %d", rec.Code, rec.Body, byPassword.Code)
	}
	withoutTokens := func(body []byte) string {
		var session map[string]any
		if err := json.Unmarshal(body, &session); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"token", "refresh_token"} {
			if value, _ := session[name].(string); value == "" {
				t.Errorf("%s absent", name)
			}
			session[name] = ""
		}
		return fmt.Sprint(session)
	}
	if got, want := withoutTokens(rec.Body.Bytes()), withoutTokens(byPassword.Body.Bytes()); got != want {
		t.Errorf("session = %s, attendu %s", got, want)
	}

	// Un refus compte comme un mot de passe incorrect, avec une réponse toujours identique.
	first := finish("/api/auth/passkey/finish", login.Token, nil, "")
	if count, _ := f.redis.Get(failures); first.Code != http.StatusUnauthorized || count != "1" {
		t.Errorf("rejouée: statut %d, échecs %q", first.Code, count)
	}
	if strings.Contains(first.Body.String(), "zoe") || !strings.Contains(first.Body.String(), apierror.ErrPasskeyLoginFailed) {
		t.Errorf("réponse = %s", first.Body)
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
	cleanExpired(context.Background(), fakeCleaner{"sessions", &done}, fakeCleaner{"invitations", &done}, fakeCleaner{"emails", &done}, fakeCleaner{"resets", &done})
	if want := []string{"sessions", "invitations", "emails", "resets"}; !slices.Equal(done, want) {
		t.Errorf("nettoyages = %v, attendu %v", done, want)
	}
}

func TestApp_PasswordReset(t *testing.T) {
	t.Run("demande", func(t *testing.T) {
		f := newAppFixture(t, "1")
		searched := make(chan struct{})
		f.passwordResets.EXPECT().FindTarget(gomock.Any(), "zoe").DoAndReturn(func(context.Context, string) (model.PasswordResetTarget, error) {
			close(searched)
			return model.PasswordResetTarget{}, repository.ErrPasswordResetTarget
		})
		if rec := f.send("POST", "/api/auth/password/forgot", `{"identifier":"zoe"}`, ""); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Errorf("statut %d: %s", rec.Code, rec.Body)
		}
		select {
		case <-searched:
		case <-time.After(10 * time.Second):
			t.Fatal("la demande est perdue")
		}
	})
	t.Run("sans emails : la demande n'existe pas, le lien du serveur marche", func(t *testing.T) {
		f := newAppFixture(t, "1", func(cfg *config.Config) { cfg.SMTPHost = "" })
		if rec := f.send("POST", "/api/auth/password/forgot", `{"identifier":"zoe"}`, ""); rec.Code != http.StatusNotFound {
			t.Errorf("demande: statut %d", rec.Code)
		}
		f.passwordResets.EXPECT().FindUserID(gomock.Any(), gomock.Any()).Return(7, nil)
		f.users.EXPECT().FindBandsWithRoleByUserID(gomock.Any(), 7).Return(nil, nil)
		f.passwordResets.EXPECT().Reset(gomock.Any(), gomock.Any()).Return(model.PasswordResetResult{}, nil)
		rec := f.send("POST", "/api/auth/password/reset", `{"token":"T","new_password":"Password123!"}`, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"refresh_token"`) || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("statut %d: %s", rec.Code, rec.Body)
		}
	})
	t.Run("lien refusé", func(t *testing.T) {
		f := newAppFixture(t, "1")
		f.passwordResets.EXPECT().FindUserID(gomock.Any(), gomock.Any()).Return(0, repository.ErrInvalidPasswordReset)
		rec := f.send("POST", "/api/auth/password/reset", `{"token":"T","new_password":"Password123!"}`, "")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "INVALID_PASSWORD_RESET") {
			t.Errorf("statut %d: %s", rec.Code, rec.Body)
		}
	})
}

func TestRunCommand(t *testing.T) {
	ctx := context.Background()
	ctrl := gomock.NewController(t)
	users, resets := mocks.NewMockUserRepository(ctrl), mocks.NewMockPasswordResetRepository(ctrl)
	svc := service.PasswordResetService{Users: service.UserService{UserRepo: users}, Resets: resets}

	var out bytes.Buffer
	for name, c := range map[string]struct {
		args   []string
		origin string
	}{
		"sans nom":          {[]string{"reset-link"}, "https://setly.test"},
		"commande inconnue": {[]string{"autre", "zoe"}, "https://setly.test"},
		"adresse manquante": {[]string{"reset-link", "zoe"}, ""},
	} {
		if err := runCommand(ctx, c.args, c.origin, svc, &out); err == nil || out.Len() != 0 {
			t.Errorf("%s: %v, %q", name, err, out.String())
		}
	}
	users.EXPECT().FindUserByUsername(ctx, "zoe").Return(model.User{ID: 7, Username: "zoe"}, nil)
	resets.EXPECT().Save(ctx, gomock.Any()).Return(nil)
	if err := runCommand(ctx, []string{"reset-link", "zoe"}, "https://setly.test/", svc, &out); err != nil || !strings.Contains(out.String(), "\nhttps://setly.test/reset-password#") {
		t.Errorf("%v, %q", err, out.String())
	}
}
