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

type PasskeyHandler struct {
	PasskeyService *service.PasskeyService
}

func mapPasskeyError(err error, operation string) error {
	switch {
	case errors.Is(err, cache.ErrUnavailable):
		log.Printf("[ERROR][passkey] %s: %v", operation, err)
		return apierror.ServiceUnavailable("Les passkeys sont momentanément indisponibles. Réessayez plus tard.")
	case errors.Is(err, service.ErrPasskeyLoginFailed):
		return apierror.PasskeyLoginFailed()
	case errors.Is(err, service.ErrInvalidPasskeyChallenge):
		return apierror.InvalidPasskeyChallenge()
	case errors.Is(err, service.ErrPasskeyRefused):
		return apierror.PasskeyRefused()
	case errors.Is(err, repository.ErrPasskeyTaken):
		return apierror.PasskeyTaken()
	case errors.Is(err, repository.ErrTooManyPasskeys):
		return apierror.TooManyPasskeys()
	case errors.Is(err, repository.ErrPasskeyNotFound):
		return apierror.NotFound("Passkey")
	case errors.Is(err, repository.ErrLastLoginMethod):
		return apierror.LastPasskey()
	case errors.Is(err, repository.ErrSessionOutdated):
		return apierror.SessionOutdated()
	default:
		return mapUserError(err, operation)
	}
}

// BeginLogin répond 201 et non 200 : le limiteur de débit efface les échecs de connexion de
// l'IP sur un 200, et cette route n'authentifie personne.
func (h PasskeyHandler) BeginLogin(w http.ResponseWriter, r *http.Request) error {
	request, err := h.PasskeyService.BeginLogin(r.Context())
	if err != nil {
		return mapPasskeyError(err, "demande de connexion")
	}
	respondPasskeyRequest(w, request)
	return nil
}

func (h PasskeyHandler) FinishLogin(w http.ResponseWriter, r *http.Request) error {
	payload, err := DecodeJSON[service.PasskeyResponsePayload](r)
	if err != nil {
		return err
	}
	session, err := h.PasskeyService.FinishLogin(r.Context(), payload)
	if err != nil {
		return mapPasskeyError(err, "connexion par passkey")
	}
	RespondOK(w, session)
	return nil
}

func (h PasskeyHandler) List(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	passkeys, err := h.PasskeyService.List(r.Context(), userID)
	if err != nil {
		return mapPasskeyError(err, "lecture des passkeys")
	}
	RespondOK(w, passkeys)
	return nil
}

func (h PasskeyHandler) BeginRegistration(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.BeginPasskeyPayload](r)
	if err != nil {
		return err
	}
	request, err := h.PasskeyService.BeginRegistration(r.Context(), userID, payload)
	if err != nil {
		return mapPasskeyError(err, "demande d'ajout d'une passkey")
	}
	respondPasskeyRequest(w, request)
	return nil
}

func (h PasskeyHandler) FinishRegistration(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.PasskeyResponsePayload](r)
	if err != nil {
		return err
	}
	passkey, err := h.PasskeyService.FinishRegistration(r.Context(), userID, GetSessionIssuedAt(r), payload)
	if err != nil {
		return mapPasskeyError(err, "ajout d'une passkey")
	}
	RespondCreated(w, passkey)
	return nil
}

func (h PasskeyHandler) Rename(w http.ResponseWriter, r *http.Request) error {
	userID, id, err := passkeyTarget(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.RenamePasskeyPayload](r)
	if err != nil {
		return err
	}
	if err := h.PasskeyService.Rename(r.Context(), userID, id, payload); err != nil {
		return mapPasskeyError(err, "renommage d'une passkey")
	}
	RespondNoContent(w)
	return nil
}

func (h PasskeyHandler) Delete(w http.ResponseWriter, r *http.Request) error {
	userID, id, err := passkeyTarget(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.PasswordConfirmationPayload](r)
	if err != nil {
		return err
	}
	if err := h.PasskeyService.Delete(r.Context(), userID, id, GetSessionIssuedAt(r), payload); err != nil {
		return mapPasskeyError(err, "suppression d'une passkey")
	}
	RespondNoContent(w)
	return nil
}

func passkeyTarget(r *http.Request) (userID, id int, err error) {
	if userID, err = GetUserID(r); err != nil {
		return 0, 0, err
	}
	id, err = GetIntParam(r, "id")
	return userID, id, err
}

// respondPasskeyRequest : le token retrouve le challenge, aucun intermédiaire ne le garde.
func respondPasskeyRequest(w http.ResponseWriter, request *service.PasskeyRequest) {
	w.Header().Set("Cache-Control", "no-store")
	RespondCreated(w, request)
}
