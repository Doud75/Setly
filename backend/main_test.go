package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"setlist/api/middleware"
	"setlist/api/model"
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

	"POST /api/bands":                               {userOnly, false, ""},
	"GET /api/bands/{bandId}/members":               {band, false, model.ScopeBandsRead},
	"POST /api/bands/{bandId}/members":              {band, true, ""},
	"PUT /api/bands/{bandId}/members/{userId}/role": {band, true, ""},
	"DELETE /api/bands/{bandId}/members/{userId}":   {band, true, ""},
	"DELETE /api/bands/{bandId}/members/me":         {userOnly, false, ""},
	"POST /api/bands/{bandId}/invitations":          {band, true, ""},
	"POST /api/invitations/{token}/accept":          {userOnly, false, ""},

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
