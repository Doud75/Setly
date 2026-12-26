package handler

import (
	"errors"
	"log"
	"net/http"
	"setlist/api/apierror"
	"setlist/api/repository"
	"setlist/api/service"
	"setlist/cache"
)

type EmailHandler struct {
	EmailService *service.EmailService
	// ClientIP retourne l'adresse du client, derrière les proxys de confiance.
	ClientIP func(*http.Request) string
}

func mapEmailError(err error, operation string) error {
	switch {
	case errors.Is(err, cache.ErrUnavailable):
		log.Printf("[ERROR][email] %s: %v", operation, err)
		return apierror.ServiceUnavailable("Cette action est momentanément indisponible. Réessayez plus tard.")
	case errors.Is(err, service.ErrTooManyAttempts):
		return apierror.TooManyPasswordAttempts()
	case errors.Is(err, service.ErrTooManyEmails):
		return apierror.TooManyEmails()
	case errors.Is(err, repository.ErrSessionOutdated):
		return apierror.SessionOutdated()
	case errors.Is(err, repository.ErrNoPendingEmail):
		return apierror.NoPendingEmail()
	case errors.Is(err, repository.ErrInvalidEmailToken):
		return apierror.InvalidEmailToken()
	case errors.Is(err, repository.ErrEmailTaken):
		return apierror.EmailTaken()
	default:
		return mapUserError(err, operation)
	}
}

func (h EmailHandler) requester(r *http.Request) (service.EmailRequester, error) {
	userID, err := GetUserID(r)
	if err != nil {
		return service.EmailRequester{}, err
	}
	return service.EmailRequester{UserID: userID, SessionIssuedAt: GetSessionIssuedAt(r), IP: h.ClientIP(r)}, nil
}

func (h EmailHandler) Get(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	status, err := h.EmailService.Status(r.Context(), userID)
	if err != nil {
		return mapEmailError(err, "lecture de l'email")
	}
	RespondOK(w, status)
	return nil
}

// Request répond de la même façon que l'adresse soit libre ou déjà confirmée ailleurs.
func (h EmailHandler) Request(w http.ResponseWriter, r *http.Request) error {
	by, err := h.requester(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.EmailPayload](r)
	if err != nil {
		return err
	}
	response, err := h.EmailService.Request(r.Context(), by, payload)
	if err != nil {
		return mapEmailError(err, "ajout de l'email")
	}
	RespondCreated(w, response)
	return nil
}

func (h EmailHandler) Resend(w http.ResponseWriter, r *http.Request) error {
	by, err := h.requester(r)
	if err != nil {
		return err
	}
	response, err := h.EmailService.Resend(r.Context(), by)
	if err != nil {
		return mapEmailError(err, "renvoi de la confirmation")
	}
	RespondCreated(w, response)
	return nil
}

// Confirm répond 204 et non 200 : le limiteur de débit efface les échecs de connexion de
// l'IP sur un 200, et cette route n'authentifie personne.
func (h EmailHandler) Confirm(w http.ResponseWriter, r *http.Request) error {
	payload, err := DecodeJSON[service.ConfirmEmailPayload](r)
	if err != nil {
		return err
	}
	if err := h.EmailService.Confirm(r.Context(), payload); err != nil {
		return mapEmailError(err, "confirmation de l'email")
	}
	RespondNoContent(w)
	return nil
}

func (h EmailHandler) Remove(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.PasswordConfirmationPayload](r)
	if err != nil {
		return err
	}
	if err := h.EmailService.Remove(r.Context(), userID, GetSessionIssuedAt(r), payload); err != nil {
		return mapEmailError(err, "retrait de l'email")
	}
	RespondNoContent(w)
	return nil
}
