package handler

import (
	"errors"
	"net/http"
	"setlist/api/apierror"
	"setlist/api/repository"
	"setlist/api/service"
)

type PasswordResetHandler struct {
	PasswordResetService service.PasswordResetService
	// ClientIP retourne l'adresse du client, derrière les proxys de confiance.
	ClientIP func(*http.Request) string
}

// Request répond de la même façon que le compte existe ou non.
func (h PasswordResetHandler) Request(w http.ResponseWriter, r *http.Request) error {
	payload, err := DecodeJSON[service.ForgotPasswordPayload](r)
	if err != nil {
		return err
	}
	if err := h.PasswordResetService.Request(r.Context(), h.ClientIP(r), payload); err != nil {
		return mapEmailError(err, "demande de réinitialisation")
	}
	RespondNoContent(w)
	return nil
}

func (h PasswordResetHandler) Reset(w http.ResponseWriter, r *http.Request) error {
	payload, err := DecodeJSON[service.ResetPasswordPayload](r)
	if err != nil {
		return err
	}
	session, err := h.PasswordResetService.Reset(r.Context(), payload)
	if errors.Is(err, repository.ErrInvalidPasswordReset) {
		return apierror.InvalidPasswordReset()
	}
	if err != nil {
		return mapUserError(err, "réinitialisation du mot de passe")
	}
	w.Header().Set("Cache-Control", "no-store")
	RespondOK(w, session)
	return nil
}
