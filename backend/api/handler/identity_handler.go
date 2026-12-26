package handler

import (
	"errors"
	"log"
	"net/http"
	"setlist/api/apierror"
	"setlist/api/repository"
	"setlist/api/service"
	"setlist/auth/oauth"
	"setlist/cache"
)

type IdentityHandler struct {
	IdentityService service.IdentityService
}

func mapIdentityError(err error, operation string) error {
	switch {
	case errors.Is(err, oauth.ErrUnavailable), errors.Is(err, cache.ErrUnavailable):
		log.Printf("[ERROR][google] %s: %v", operation, err)
		return apierror.ServiceUnavailable("La connexion avec Google est momentanément indisponible. Réessayez plus tard.")
	case errors.Is(err, oauth.ErrInvalidIdentity):
		log.Printf("[Warning][google] %s: %v", operation, err)
		return apierror.GoogleAuthFailed()
	case errors.Is(err, service.ErrInvalidOAuthState):
		return apierror.InvalidOAuthState()
	case errors.Is(err, service.ErrOAuthAccountMismatch):
		return apierror.Forbidden("Cette demande vient d'un autre compte.")
	case errors.Is(err, service.ErrOtherGoogleAccount):
		return apierror.OtherGoogleAccount()
	case errors.Is(err, service.ErrTooManyAttempts):
		return apierror.TooManyPasswordAttempts()
	case errors.Is(err, service.ErrInvalidSignupToken):
		return apierror.InvalidSignupToken()
	case errors.Is(err, repository.ErrSessionOutdated):
		return apierror.SessionOutdated()
	case errors.Is(err, repository.ErrIdentityTaken):
		return apierror.IdentityTaken()
	case errors.Is(err, repository.ErrProviderAlreadyLinked):
		return apierror.ProviderAlreadyLinked()
	case errors.Is(err, repository.ErrIdentityNotFound):
		return apierror.NotFound("Compte Google lié")
	case errors.Is(err, repository.ErrLastLoginMethod):
		return apierror.LastLoginMethod()
	default:
		return mapUserError(err, operation)
	}
}

func (h IdentityHandler) List(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	methods, err := h.IdentityService.ListLoginMethods(r.Context(), userID)
	if err != nil {
		return mapIdentityError(err, "lecture des moyens de connexion")
	}
	RespondOK(w, methods)
	return nil
}

// StartGoogleLogin répond 201 et non 200 : le limiteur de débit efface les échecs
// de connexion de l'IP sur un 200, et cette route n'authentifie personne.
func (h IdentityHandler) StartGoogleLogin(w http.ResponseWriter, r *http.Request) error {
	response, err := h.IdentityService.StartGoogleLogin(r.Context())
	if err != nil {
		return mapIdentityError(err, "départ vers Google")
	}
	RespondCreated(w, response)
	return nil
}

// GoogleCallback répond 200 avec une session, ou 201 avec un signup_token quand
// l'identité est inconnue (même raison que StartGoogleLogin).
func (h IdentityHandler) GoogleCallback(w http.ResponseWriter, r *http.Request) error {
	payload, err := DecodeJSON[service.OAuthCallbackPayload](r)
	if err != nil {
		return err
	}
	session, signup, err := h.IdentityService.LoginWithGoogle(r.Context(), payload)
	if err != nil {
		return mapIdentityError(err, "connexion avec Google")
	}
	if signup != nil {
		RespondCreated(w, signup)
		return nil
	}
	RespondOK(w, session)
	return nil
}

func (h IdentityHandler) CompleteGoogleSignup(w http.ResponseWriter, r *http.Request) error {
	payload, err := DecodeJSON[service.CompleteSignupPayload](r)
	if err != nil {
		return err
	}
	session, err := h.IdentityService.CompleteGoogleSignup(r.Context(), payload)
	if err != nil {
		return mapIdentityError(err, "inscription avec Google")
	}
	RespondCreated(w, session)
	return nil
}

func (h IdentityHandler) StartGoogleLink(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.PasswordConfirmationPayload](r)
	if err != nil {
		return err
	}
	response, err := h.IdentityService.StartGoogleLink(r.Context(), userID, payload)
	if err != nil {
		return mapIdentityError(err, "départ vers Google")
	}
	RespondCreated(w, response)
	return nil
}

func (h IdentityHandler) LinkGoogle(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.OAuthCallbackPayload](r)
	if err != nil {
		return err
	}
	if err := h.IdentityService.LinkGoogle(r.Context(), userID, GetSessionIssuedAt(r), payload); err != nil {
		return mapIdentityError(err, "liaison du compte Google")
	}
	RespondNoContent(w)
	return nil
}

func (h IdentityHandler) StartGoogleConfirmation(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.StartGoogleConfirmationPayload](r)
	if err != nil {
		return err
	}
	response, err := h.IdentityService.StartGoogleConfirmation(r.Context(), userID, payload)
	if err != nil {
		return mapIdentityError(err, "départ vers Google")
	}
	RespondCreated(w, response)
	return nil
}

func (h IdentityHandler) ConfirmWithGoogle(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.OAuthCallbackPayload](r)
	if err != nil {
		return err
	}
	confirmation, err := h.IdentityService.ConfirmWithGoogle(r.Context(), userID, payload)
	if err != nil {
		return mapIdentityError(err, "confirmation avec Google")
	}
	w.Header().Set("Cache-Control", "no-store")
	RespondCreated(w, confirmation)
	return nil
}

func (h IdentityHandler) UnlinkGoogle(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	payload, err := DecodeJSON[service.PasswordConfirmationPayload](r)
	if err != nil {
		return err
	}
	if err := h.IdentityService.UnlinkGoogle(r.Context(), userID, payload); err != nil {
		return mapIdentityError(err, "déliaison du compte Google")
	}
	RespondNoContent(w)
	return nil
}
