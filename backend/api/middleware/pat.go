package middleware

import (
	"context"
	"errors"
	"log"
	"net/http"
	"setlist/api/apierror"
	"setlist/api/model"
	"setlist/api/service"
)

// PATAccess déclare ce qu'une route accepte d'un token d'accès personnel (PAT).
// La valeur zéro refuse tous les PAT.
type PATAccess struct {
	scope string
}

// DenyPAT ferme la route aux PAT : seule une session JWT y accède, et seulement si elle
// a été émise après le dernier changement de mot de passe.
var DenyPAT = PATAccess{}

// RequireScope ouvre la route aux PAT qui couvrent le scope donné.
func RequireScope(scope string) PATAccess {
	return PATAccess{scope: scope}
}

// APITokenAuthenticator retourne service.ErrInvalidAPIToken pour un token
// refusé ; toute autre erreur est une panne.
type APITokenAuthenticator interface {
	Authenticate(ctx context.Context, token string) (model.APIToken, error)
}

// PATAuth regroupe ce qu'il faut pour accepter des PAT à côté des JWT. À
// construire avec NewPATAuth.
type PATAuth struct {
	tokens  APITokenAuthenticator
	limiter *RateLimiter
}

func NewPATAuth(tokens APITokenAuthenticator, limiter *RateLimiter) PATAuth {
	return PATAuth{tokens: tokens, limiter: limiter}
}

// authenticate vérifie la validité du token avant le scope : un token révoqué
// reçoit 401 même sur une route fermée aux PAT.
func (p PATAuth) authenticate(w http.ResponseWriter, r *http.Request, token string, access PATAccess) (int, bool) {
	apiToken, err := p.tokens.Authenticate(r.Context(), token)
	if errors.Is(err, service.ErrInvalidAPIToken) {
		apierror.Write(w, apierror.Unauthorized("Token invalide."))
		return 0, false
	}
	if err != nil {
		log.Printf("[ERROR][api-token] vérification du token: %v", err)
		apierror.Write(w, apierror.InternalError("vérification du token"))
		return 0, false
	}

	if retryAfter, exceeded := p.limiter.apiTokenRateExceeded(r.Context(), apiToken.ID); exceeded {
		writeRateExceeded(w, retryAfter)
		return 0, false
	}

	if access.scope == "" {
		apierror.Write(w, apierror.InsufficientScope("Cette route n'est pas accessible avec un token d'accès personnel."))
		return 0, false
	}
	if !apiToken.HasScope(access.scope) {
		apierror.Write(w, apierror.InsufficientScope("Ce token n'a pas l'autorisation requise : "+access.scope+"."))
		return 0, false
	}

	return apiToken.UserID, true
}
