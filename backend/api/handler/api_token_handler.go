package handler

import (
	"errors"
	"log"
	"net/http"
	"setlist/api/apierror"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/service"
)

type APITokenHandler struct {
	APITokenService service.APITokenService
}

func mapAPITokenError(err error, operation string) error {
	var ve *service.ValidationError
	switch {
	case errors.Is(err, repository.ErrAPITokenNotFound):
		return apierror.NotFound("Token")
	case errors.Is(err, repository.ErrSessionOutdated):
		return apierror.Unauthorized("Votre mot de passe a changé depuis l'ouverture de cette session. Reconnectez-vous.")
	case errors.As(err, &ve):
		return apierror.ValidationFailed(ve.Msg)
	default:
		log.Printf("[ERROR][api-token] %s: %v", operation, err)
		return apierror.InternalError(operation)
	}
}

func (h APITokenHandler) Create(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}

	payload, err := DecodeJSON[service.CreateAPITokenPayload](r)
	if err != nil {
		return err
	}

	created, err := h.APITokenService.Create(r.Context(), userID, GetSessionIssuedAt(r), payload)
	if err != nil {
		return mapAPITokenError(err, "création du token d'accès")
	}

	// Seule réponse qui porte le secret : aucun cache ne doit la garder.
	w.Header().Set("Cache-Control", "no-store")
	RespondCreated(w, created)
	return nil
}

func (h APITokenHandler) List(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}

	tokens, err := h.APITokenService.List(r.Context(), userID)
	if err != nil {
		return mapAPITokenError(err, "récupération des tokens d'accès")
	}
	if tokens == nil {
		tokens = make([]model.APIToken, 0)
	}

	RespondOK(w, tokens)
	return nil
}

func (h APITokenHandler) Revoke(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}

	tokenID, err := GetIntParam(r, "id")
	if err != nil {
		return err
	}

	if err := h.APITokenService.Revoke(r.Context(), userID, tokenID); err != nil {
		return mapAPITokenError(err, "révocation du token d'accès")
	}

	RespondNoContent(w)
	return nil
}
