// Package oauth authentifie un utilisateur auprès d'un fournisseur OpenID Connect.
package oauth

import (
	"context"
	"errors"
)

var (
	// ErrUnavailable : le fournisseur ne répond pas, ou refuse notre configuration.
	ErrUnavailable = errors.New("identity provider unavailable")
	// ErrInvalidIdentity : le code ou l'id_token présenté n'est pas valide.
	ErrInvalidIdentity = errors.New("invalid identity")
)

// Identity est une identité vérifiée. Subject est le seul identifiant stable ;
// Name ne sert qu'à proposer un nom d'utilisateur, et Email qu'à l'affichage.
type Identity struct {
	Subject string
	Name    string
	Email   string
}

// Provider retourne des erreurs qui enveloppent ErrUnavailable ou
// ErrInvalidIdentity. Leur texte ne contient ni code, ni token, ni
// secret, ni email.
type Provider interface {
	AuthCodeURL(ctx context.Context, state, nonce, verifier string) (string, error)
	Exchange(ctx context.Context, code, nonce, verifier string) (Identity, error)
}
