package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/auth"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	apiTokenMaxNameLength    = 100
	apiTokenMaxExpiresInDays = 365
	apiTokenTouchInterval    = time.Minute
)

// ErrInvalidAPIToken couvre un token inconnu, expiré ou révoqué, sans dire
// lequel des trois à l'appelant.
var ErrInvalidAPIToken = errors.New("invalid api token")

type APITokenService struct {
	APITokenRepo repository.APITokenRepository
}

type CreateAPITokenPayload struct {
	Name          string   `json:"name"`
	Scopes        []string `json:"scopes"`
	ExpiresInDays *int     `json:"expires_in_days"`
}

// CreatedAPIToken est la seule structure qui porte le token en clair.
type CreatedAPIToken struct {
	model.APIToken
	Token string `json:"token"`
}

// Create reçoit la date d'émission de la session qui fait la demande : le dépôt refuse
// celles d'avant le dernier changement de mot de passe (repository.ErrSessionOutdated).
func (s APITokenService) Create(ctx context.Context, userID int, sessionIssuedAt time.Time, payload CreateAPITokenPayload) (*CreatedAPIToken, error) {
	name := SanitizeString(payload.Name)
	if name == "" {
		return nil, &ValidationError{Msg: "le nom du token est requis"}
	}
	if utf8.RuneCountInString(name) > apiTokenMaxNameLength {
		return nil, &ValidationError{Msg: fmt.Sprintf("le nom du token ne peut pas dépasser %d caractères", apiTokenMaxNameLength)}
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return nil, &ValidationError{Msg: "le nom du token contient des caractères non autorisés"}
	}

	scopes, err := normalizeScopes(payload.Scopes)
	if err != nil {
		return nil, err
	}

	var expiresAt *time.Time
	if payload.ExpiresInDays != nil {
		days := *payload.ExpiresInDays
		if days < 1 || days > apiTokenMaxExpiresInDays {
			return nil, &ValidationError{Msg: fmt.Sprintf("la durée de validité doit être comprise entre 1 et %d jours", apiTokenMaxExpiresInDays)}
		}
		t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		expiresAt = &t
	}

	clear, prefix, err := auth.GenerateAPIToken()
	if err != nil {
		return nil, err
	}

	token := model.APIToken{
		UserID:    userID,
		Name:      name,
		TokenHash: auth.HashAPIToken(clear),
		Prefix:    prefix,
		Scopes:    scopes,
		ExpiresAt: expiresAt,
	}
	if err := s.APITokenRepo.Create(ctx, &token, sessionIssuedAt); err != nil {
		return nil, err
	}

	return &CreatedAPIToken{APIToken: token, Token: clear}, nil
}

// normalizeScopes refuse une liste vide ou un scope inconnu, et retourne les
// scopes sans doublon.
func normalizeScopes(requested []string) ([]string, error) {
	if len(requested) == 0 {
		return nil, &ValidationError{Msg: "au moins une autorisation est requise"}
	}
	scopes := make([]string, 0, len(model.APITokenScopes))
	for _, scope := range requested {
		if !slices.Contains(model.APITokenScopes, scope) {
			return nil, &ValidationError{Msg: "autorisation inconnue"}
		}
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	return scopes, nil
}

func (s APITokenService) List(ctx context.Context, userID int) ([]model.APIToken, error) {
	return s.APITokenRepo.ListActiveByUserID(ctx, userID)
}

func (s APITokenService) Revoke(ctx context.Context, userID int, tokenID int) error {
	return s.APITokenRepo.Revoke(ctx, userID, tokenID)
}

// Authenticate relit le token en base à chaque appel, pour qu'une révocation
// prenne effet immédiatement. Toute erreur autre que ErrInvalidAPIToken est une
// panne, pas un refus.
func (s APITokenService) Authenticate(ctx context.Context, clear string) (model.APIToken, error) {
	token, err := s.APITokenRepo.FindByHash(ctx, auth.HashAPIToken(clear))
	if errors.Is(err, repository.ErrAPITokenNotFound) {
		return model.APIToken{}, ErrInvalidAPIToken
	}
	if err != nil {
		return model.APIToken{}, err
	}

	now := time.Now()
	if token.RevokedAt != nil || (token.ExpiresAt != nil && !now.Before(*token.ExpiresAt)) {
		return model.APIToken{}, ErrInvalidAPIToken
	}

	if token.LastUsedAt == nil || now.Sub(*token.LastUsedAt) >= apiTokenTouchInterval {
		if err := s.APITokenRepo.TouchLastUsed(ctx, token.ID); err != nil {
			log.Printf("[api-token] last_used_at non mis à jour pour le token %d: %v", token.ID, err)
		}
	}

	return token, nil
}
