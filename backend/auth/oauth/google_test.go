package oauth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	testClientID = "client-id"
	testSecret   = "client-secret"
	testRedirect = "http://localhost:4000/auth/google/callback"
	testNonce    = "nonce-attendu"
	testVerifier = "verifier-pkce"
	testCode     = "code-a-usage-unique"
)

// fakeIssuer est un serveur OIDC local : aucun test n'appelle Google.
type fakeIssuer struct {
	*httptest.Server
	idToken       string
	discoveryDown bool
	keysDown      bool
	tokenStatus   int
	tokenError    string
	discoveries   int
	tokenRequests []url.Values
}

func newFakeIssuer(t *testing.T, key *rsa.PrivateKey) *fakeIssuer {
	t.Helper()
	f := &fakeIssuer{}
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		f.discoveries++
		if f.discoveryDown {
			http.Error(w, "panne", http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{
			"issuer":                 f.URL,
			"authorization_endpoint": f.URL + "/authorize",
			"token_endpoint":         f.URL + "/token",
			"jwks_uri":               f.URL + "/keys",
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		if f.keysDown {
			http.Error(w, "panne", http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "test",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.tokenRequests = append(f.tokenRequests, r.PostForm)
		if f.tokenStatus != 0 {
			writeJSON(w, f.tokenStatus, map[string]string{"error": f.tokenError, "error_description": "détail " + r.PostForm.Get("code")})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"access_token": "acces", "token_type": "Bearer", "id_token": f.idToken})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func sign(t *testing.T, key *rsa.PrivateKey, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = "test"
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func validClaims(issuer string) jwt.MapClaims {
	return jwt.MapClaims{
		"iss": issuer, "aud": testClientID, "sub": "sub-1", "nonce": testNonce, "name": "Zoé Dupont", "email": "zoe@exemple.test",
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	}
}

func TestGoogleProvider_AuthCodeURL(t *testing.T) {
	issuer := newFakeIssuer(t, newKey(t))
	provider := newProvider(issuer.URL, testClientID, testSecret, testRedirect)
	if issuer.discoveries != 0 {
		t.Fatal("la construction ne doit faire aucun appel réseau")
	}

	raw, err := provider.AuthCodeURL(context.Background(), "etat", testNonce, testVerifier)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	challenge := sha256.Sum256([]byte(testVerifier))
	want := map[string]string{
		"client_id": testClientID, "redirect_uri": testRedirect, "response_type": "code",
		"scope": "openid profile email", "prompt": "select_account", "state": "etat", "nonce": testNonce,
		"code_challenge_method": "S256",
		"code_challenge":        base64.RawURLEncoding.EncodeToString(challenge[:]),
	}
	for name, value := range want {
		if got := parsed.Query().Get(name); got != value {
			t.Errorf("%s = %q, attendu %q", name, got, value)
		}
	}
	if strings.Contains(raw, testSecret) || strings.Contains(raw, testVerifier) {
		t.Error("l'URL contient un secret")
	}
}

func TestGoogleProvider_DiscoveryIsRetriedThenCached(t *testing.T) {
	issuer := newFakeIssuer(t, newKey(t))
	issuer.discoveryDown = true
	provider := newProvider(issuer.URL, testClientID, testSecret, testRedirect)

	if _, err := provider.AuthCodeURL(context.Background(), "s", "n", "v"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("erreur = %v, attendu ErrUnavailable", err)
	}
	issuer.discoveryDown = false
	for range 2 {
		if _, err := provider.AuthCodeURL(context.Background(), "s", "n", "v"); err != nil {
			t.Fatal(err)
		}
	}
	if issuer.discoveries != 2 {
		t.Errorf("%d découvertes, attendu 2 (un échec, un succès mémorisé)", issuer.discoveries)
	}
}

func TestGoogleProvider_Exchange(t *testing.T) {
	key, otherKey := newKey(t), newKey(t)
	with := func(name string, value any) func(jwt.MapClaims) {
		return func(c jwt.MapClaims) { c[name] = value }
	}
	without := func(name string) func(jwt.MapClaims) {
		return func(c jwt.MapClaims) { delete(c, name) }
	}

	tests := []struct {
		name    string
		claims  func(jwt.MapClaims)
		signer  *rsa.PrivateKey
		prepare func(*fakeIssuer)
		want    error
	}{
		{name: "valide"},
		{name: "aud d'une autre application", claims: with("aud", "autre-client"), want: ErrInvalidIdentity},
		{name: "iss différent", claims: with("iss", "https://pirate.test"), want: ErrInvalidIdentity},
		{name: "nonce différent", claims: with("nonce", "autre"), want: ErrInvalidIdentity},
		{name: "nonce absent", claims: without("nonce"), want: ErrInvalidIdentity},
		{name: "expiré", claims: with("exp", time.Now().Add(-time.Minute).Unix()), want: ErrInvalidIdentity},
		{name: "sub absent", claims: without("sub"), want: ErrInvalidIdentity},
		{name: "signature d'une autre clé", signer: otherKey, want: ErrInvalidIdentity},
		{name: "id_token illisible", prepare: func(f *fakeIssuer) { f.idToken = "pas-un-jwt" }, want: ErrInvalidIdentity},
		{name: "code refusé", prepare: func(f *fakeIssuer) { f.tokenStatus, f.tokenError = 400, "invalid_grant" }, want: ErrInvalidIdentity},
		{name: "configuration refusée", prepare: func(f *fakeIssuer) { f.tokenStatus, f.tokenError = 401, "invalid_client" }, want: ErrUnavailable},
		{name: "panne de l'échange", prepare: func(f *fakeIssuer) { f.tokenStatus = 500 }, want: ErrUnavailable},
		{name: "panne des clés", prepare: func(f *fakeIssuer) { f.keysDown = true }, want: ErrUnavailable},
		{name: "panne de la découverte", prepare: func(f *fakeIssuer) { f.discoveryDown = true }, want: ErrUnavailable},
		{name: "serveur injoignable", prepare: func(f *fakeIssuer) { f.Close() }, want: ErrUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issuer := newFakeIssuer(t, key)
			claims := maps.Clone(validClaims(issuer.URL))
			if tt.claims != nil {
				tt.claims(claims)
			}
			signer := key
			if tt.signer != nil {
				signer = tt.signer
			}
			issuer.idToken = sign(t, signer, claims)
			if tt.prepare != nil {
				tt.prepare(issuer)
			}

			identity, err := newProvider(issuer.URL, testClientID, testSecret, testRedirect).
				Exchange(context.Background(), testCode, testNonce, testVerifier)

			if len(issuer.tokenRequests) > 1 {
				t.Errorf("le code a été présenté %d fois", len(issuer.tokenRequests))
			}
			if tt.want != nil {
				if !errors.Is(err, tt.want) {
					t.Fatalf("erreur = %v, attendu %v", err, tt.want)
				}
				for _, secret := range []string{testCode, testSecret, testVerifier, testNonce, "zoe@exemple.test", issuer.idToken} {
					if strings.Contains(err.Error(), secret) {
						t.Errorf("l'erreur divulgue %q", secret)
					}
				}
				if identity != (Identity{}) {
					t.Errorf("identité retournée malgré l'erreur: %+v", identity)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if identity != (Identity{Subject: "sub-1", Name: "Zoé Dupont", Email: "zoe@exemple.test"}) {
				t.Errorf("identité = %+v", identity)
			}
			sent := issuer.tokenRequests[0]
			for name, value := range map[string]string{
				"code": testCode, "code_verifier": testVerifier, "redirect_uri": testRedirect, "client_secret": testSecret,
			} {
				if sent.Get(name) != value {
					t.Errorf("%s envoyé = %q, attendu %q", name, sent.Get(name), value)
				}
			}
		})
	}
}
