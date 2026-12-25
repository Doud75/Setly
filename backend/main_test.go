package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"setlist/api/handler"
	"setlist/api/middleware"
	"setlist/api/model"
	"setlist/api/service"
	"setlist/auth/oauth"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

const (
	band     = "auth"
	userOnly = "authUserOnly"
)

// routePolicy est la protection attendue d'une route. Un scope vide signifie que
// la route refuse tous les tokens d'accès personnels.
type routePolicy struct {
	authenticator string
	admin         bool
	scope         string
}

var protectedRoutes = map[string]routePolicy{
	"PUT /api/user/password":           {userOnly, false, ""},
	"GET /api/user/info":               {userOnly, false, model.ScopeBandsRead},
	"GET /api/user/bands":              {userOnly, false, model.ScopeBandsRead},
	"PUT /api/user/default-band":       {userOnly, false, ""},
	"POST /api/user/api-tokens":        {userOnly, false, ""},
	"GET /api/user/api-tokens":         {userOnly, false, ""},
	"DELETE /api/user/api-tokens/{id}": {userOnly, false, ""},

	"GET /api/user/invitations":              {userOnly, false, ""},
	"POST /api/user/invitations/{id}/accept": {userOnly, false, ""},
	"DELETE /api/user/invitations/{id}":      {userOnly, false, ""},

	"GET /api/user/identities":               {userOnly, false, ""},
	"POST /api/user/identities/google/start": {userOnly, false, ""},
	"POST /api/user/identities/google":       {userOnly, false, ""},
	"DELETE /api/user/identities/google":     {userOnly, false, ""},

	"POST /api/bands":                               {userOnly, false, ""},
	"GET /api/bands/{bandId}/members":               {band, false, model.ScopeBandsRead},
	"POST /api/bands/{bandId}/members":              {band, true, ""},
	"PUT /api/bands/{bandId}/members/{userId}/role": {band, true, ""},
	"DELETE /api/bands/{bandId}/members/{userId}":   {band, true, ""},
	"DELETE /api/bands/{bandId}/members/me":         {userOnly, false, ""},
	"POST /api/bands/{bandId}/invitations":          {band, true, ""},
	"POST /api/invitations/{token}/accept":          {userOnly, false, ""},

	"GET /api/bands/{bandId}/member-invitations":         {band, true, ""},
	"DELETE /api/bands/{bandId}/member-invitations/{id}": {band, true, ""},

	"POST /api/setlist":                 {band, false, model.ScopeSetlistsWrite},
	"GET /api/setlist":                  {band, false, model.ScopeSetlistsRead},
	"GET /api/setlist/{id}":             {band, false, model.ScopeSetlistsRead},
	"PUT /api/setlist/{id}":             {band, false, model.ScopeSetlistsWrite},
	"DELETE /api/setlist/{id}":          {band, true, model.ScopeSetlistsWrite},
	"POST /api/setlist/{id}/duplicate":  {band, false, model.ScopeSetlistsWrite},
	"POST /api/setlist/{id}/items":      {band, false, model.ScopeSetlistsWrite},
	"PUT /api/setlist/{id}/items/order": {band, false, model.ScopeSetlistsWrite},
	"PUT /api/setlist/item/{itemId}":    {band, false, model.ScopeSetlistsWrite},
	"DELETE /api/setlist/item/{itemId}": {band, true, model.ScopeSetlistsWrite},

	"POST /api/song":        {band, false, model.ScopeSongsWrite},
	"GET /api/song":         {band, false, model.ScopeSongsRead},
	"GET /api/song/{id}":    {band, false, model.ScopeSongsRead},
	"PUT /api/song/{id}":    {band, false, model.ScopeSongsWrite},
	"DELETE /api/song/{id}": {band, true, model.ScopeSongsWrite},

	"POST /api/interlude":     {band, false, model.ScopeInterludesWrite},
	"GET /api/interlude":      {band, false, model.ScopeInterludesRead},
	"PUT /api/interlude/{id}": {band, false, model.ScopeInterludesWrite},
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

func TestRouter_GoogleDisabled(t *testing.T) {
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

func TestRouter_GooglePublicRoutesAreRateLimited(t *testing.T) {
	for _, path := range []string{
		"/api/auth/google/start",
		"/api/auth/google/callback",
		"/api/auth/google/complete-signup",
	} {
		t.Run(path, func(t *testing.T) {
			client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			defer client.Close()
			pass := func(_ middleware.PATAccess, next http.Handler) http.Handler { return next }
			mux := newRouter(routerDeps{
				auth:            pass,
				authUserOnly:    pass,
				admin:           func(next http.Handler) http.Handler { return next },
				rateLimiter:     middleware.NewRateLimiter(true, client, nil),
				identityHandler: handler.IdentityHandler{IdentityService: service.IdentityService{Google: stubGoogle{}, Redis: client}},
				googleEnabled:   true,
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
