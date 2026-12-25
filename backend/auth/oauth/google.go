package oauth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	googleIssuer = "https://accounts.google.com"

	requestTimeout = 5 * time.Second
	// Un échange peut enchaîner la découverte, l'échange du code et la lecture des clés.
	exchangeTimeout = 10 * time.Second
)

type GoogleProvider struct {
	issuer string
	config oauth2.Config
	client *http.Client

	mu        sync.Mutex
	discovery *discovery
}

type discovery struct {
	endpoint oauth2.Endpoint
	keys     oidc.KeySet
}

// NewGoogleProvider ne fait aucun appel réseau : la découverte OIDC a lieu à la
// première utilisation, et une panne de Google n'empêche pas le démarrage.
func NewGoogleProvider(clientID, clientSecret, redirectURL string) *GoogleProvider {
	return newProvider(googleIssuer, clientID, clientSecret, redirectURL)
}

func newProvider(issuer, clientID, clientSecret, redirectURL string) *GoogleProvider {
	return &GoogleProvider{
		issuer: issuer,
		config: oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
		},
		client: &http.Client{Timeout: requestTimeout},
	}
}

func (p *GoogleProvider) AuthCodeURL(ctx context.Context, state, nonce, verifier string) (string, error) {
	d, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	config := p.config
	config.Endpoint = d.endpoint
	return config.AuthCodeURL(state,
		oidc.Nonce(nonce),
		oauth2.S256ChallengeOption(verifier),
		// Sans ce choix, Google prend d'office le seul compte connecté dans le navigateur.
		oauth2.SetAuthURLParam("prompt", "select_account"),
	), nil
}

func (p *GoogleProvider) Exchange(ctx context.Context, code, nonce, verifier string) (Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, exchangeTimeout)
	defer cancel()

	d, err := p.discover(ctx)
	if err != nil {
		return Identity{}, err
	}
	config := p.config
	config.Endpoint = d.endpoint

	token, err := config.Exchange(oidc.ClientContext(ctx, p.client), code, oauth2.VerifierOption(verifier))
	if err != nil {
		// Le corps de la réponse n'est pas repris : il finirait dans les journaux.
		var retrieveErr *oauth2.RetrieveError
		if !errors.As(err, &retrieveErr) {
			return Identity{}, fmt.Errorf("%w: échange du code: %v", ErrUnavailable, err)
		}
		if retrieveErr.ErrorCode == "invalid_grant" {
			return Identity{}, fmt.Errorf("%w: code refusé", ErrInvalidIdentity)
		}
		return Identity{}, fmt.Errorf("%w: échange du code: %s %q", ErrUnavailable, retrieveErr.Response.Status, retrieveErr.ErrorCode)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok {
		return Identity{}, fmt.Errorf("%w: id_token absent", ErrInvalidIdentity)
	}

	keys := &trackedKeySet{KeySet: d.keys}
	idToken, err := oidc.NewVerifier(p.issuer, keys, &oidc.Config{ClientID: p.config.ClientID}).Verify(ctx, rawIDToken)
	if keys.unavailable {
		return Identity{}, fmt.Errorf("%w: clés de signature illisibles", ErrUnavailable)
	}
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %v", ErrInvalidIdentity, err)
	}

	// Verify ne contrôle pas le nonce : c'est à l'appelant de le faire.
	if nonce == "" || subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return Identity{}, fmt.Errorf("%w: nonce différent", ErrInvalidIdentity)
	}
	if idToken.Subject == "" {
		return Identity{}, fmt.Errorf("%w: sub absent", ErrInvalidIdentity)
	}

	var claims struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	// Ni l'un ni l'autre n'identifie le compte : illisibles, ils sont ignorés.
	_ = idToken.Claims(&claims)

	return Identity{Subject: idToken.Subject, Name: claims.Name, Email: claims.Email}, nil
}

// discover mémorise la première découverte réussie ; un échec sera retenté. Le
// verrou n'est pas tenu pendant l'appel : une panne ne met pas les requêtes en file.
func (p *GoogleProvider) discover(ctx context.Context) (*discovery, error) {
	p.mu.Lock()
	known := p.discovery
	p.mu.Unlock()
	if known != nil {
		return known, nil
	}

	clientCtx := oidc.ClientContext(ctx, p.client)
	provider, err := oidc.NewProvider(clientCtx, p.issuer)
	if err != nil {
		return nil, fmt.Errorf("%w: découverte: %v", ErrUnavailable, err)
	}
	var metadata struct {
		JWKSURL string `json:"jwks_uri"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return nil, fmt.Errorf("%w: découverte: %v", ErrUnavailable, err)
	}

	endpoint := provider.Endpoint()
	// Sans style explicite, oauth2 rejoue un échange refusé avec le même code.
	endpoint.AuthStyle = oauth2.AuthStyleInParams
	found := &discovery{endpoint: endpoint, keys: oidc.NewRemoteKeySet(clientCtx, metadata.JWKSURL)}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.discovery == nil {
		p.discovery = found
	}
	return p.discovery, nil
}

// trackedKeySet distingue des clés impossibles à télécharger d'une signature
// fausse : go-oidc ne remonte qu'un texte dans les deux cas. Il sert à une seule
// vérification.
type trackedKeySet struct {
	oidc.KeySet
	unavailable bool
}

func (k *trackedKeySet) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	payload, err := k.KeySet.VerifySignature(ctx, jwt)
	// Seul l'échec du téléchargement enveloppe une autre erreur (« fetching keys %w »).
	k.unavailable = errors.Unwrap(err) != nil
	return payload, err
}
