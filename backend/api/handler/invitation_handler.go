package handler

import (
	"errors"
	"net/http"
	"setlist/api/apierror"
	"setlist/api/repository"
	"setlist/api/service"
)

type InvitationHandler struct {
	InvitationService service.InvitationService
}

// mapInvitationError translates invitation-related sentinel errors into typed
// API errors; anything else is reported as an internal error.
func mapInvitationError(err error, operation string) error {
	switch {
	case errors.Is(err, repository.ErrInvitationNotFound):
		return apierror.NewUserError(apierror.ErrNotFound, "Invitation introuvable", http.StatusNotFound)
	case errors.Is(err, repository.ErrInvitationExpired):
		return apierror.NewUserError(apierror.ErrInvalidRequest, "Invitation expirée", http.StatusGone)
	case errors.Is(err, service.ErrAlreadyBandMember):
		return apierror.NewUserError(apierror.ErrInvalidRequest, "Déjà membre", http.StatusConflict)
	default:
		return apierror.InternalError(operation)
	}
}

type CreateInvitationPayload struct {
	Role string `json:"role"`
}

type CreateInvitationResponse struct {
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
}

func (h InvitationHandler) CreateInvitation(w http.ResponseWriter, r *http.Request) error {
	bandID, err := GetBandID(r)
	if err != nil {
		return err
	}

	payload, err := DecodeJSON[CreateInvitationPayload](r)
	if err != nil {
		payload = CreateInvitationPayload{Role: "member"}
	}

	if payload.Role == "" {
		payload.Role = "member"
	}

	token, expiresAt, err := h.InvitationService.CreateInvitation(r.Context(), bandID, payload.Role)
	if err != nil {
		return mapInvitationError(err, "création de l'invitation")
	}

	RespondCreated(w, CreateInvitationResponse{
		Token:     token,
		ExpiresAt: expiresAt.Format("2006-01-02T15:04:05Z07:00"),
	})
	return nil
}

type GetInvitationResponse struct {
	Valid    bool   `json:"valid"`
	BandName string `json:"band_name"`
	Role     string `json:"role,omitempty"`
}

func (h InvitationHandler) GetInvitation(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	if token == "" {
		return apierror.InvalidRequest("Token manquant")
	}

	detail, err := h.InvitationService.GetInvitationDetails(r.Context(), token)
	if err != nil {
		return mapInvitationError(err, "récupération de l'invitation")
	}

	RespondOK(w, GetInvitationResponse{
		Valid:    true,
		BandName: detail.BandName,
		Role:     detail.Role,
	})
	return nil
}

type AcceptInvitationResponse struct {
	Success  bool   `json:"success"`
	BandID   int    `json:"band_id"`
	BandName string `json:"band_name"`
}

func (h InvitationHandler) AcceptInvitation(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	if token == "" {
		return apierror.InvalidRequest("Token manquant")
	}

	userID, err := GetUserID(r)
	if err != nil {
		return err
	}

	detail, err := h.InvitationService.AcceptInvitation(r.Context(), token, userID)
	if err != nil {
		return mapInvitationError(err, "acceptation de l'invitation")
	}

	RespondOK(w, AcceptInvitationResponse{
		Success:  true,
		BandID:   detail.BandID,
		BandName: detail.BandName,
	})
	return nil
}

// ListReceived liste les invitations en attente de l'utilisateur connecté.
func (h InvitationHandler) ListReceived(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}

	invitations, err := h.InvitationService.ListReceivedInvitations(r.Context(), userID)
	if err != nil {
		return mapInvitationError(err, "récupération des invitations reçues")
	}

	RespondOK(w, invitations)
	return nil
}

func (h InvitationHandler) AcceptReceived(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	invitationID, err := GetIntParam(r, "id")
	if err != nil {
		return err
	}

	band, err := h.InvitationService.AcceptReceivedInvitation(r.Context(), invitationID, userID)
	if err != nil {
		return mapInvitationError(err, "acceptation de l'invitation")
	}

	RespondOK(w, AcceptInvitationResponse{Success: true, BandID: band.ID, BandName: band.Name})
	return nil
}

func (h InvitationHandler) DeclineReceived(w http.ResponseWriter, r *http.Request) error {
	userID, err := GetUserID(r)
	if err != nil {
		return err
	}
	invitationID, err := GetIntParam(r, "id")
	if err != nil {
		return err
	}

	if err := h.InvitationService.DeclineReceivedInvitation(r.Context(), invitationID, userID); err != nil {
		return mapInvitationError(err, "refus de l'invitation")
	}

	RespondNoContent(w)
	return nil
}

// ListPending liste les invitations en attente du groupe actif.
func (h InvitationHandler) ListPending(w http.ResponseWriter, r *http.Request) error {
	bandID, err := GetBandID(r)
	if err != nil {
		return err
	}

	invitations, err := h.InvitationService.ListPendingInvitations(r.Context(), bandID)
	if err != nil {
		return mapInvitationError(err, "récupération des invitations du groupe")
	}

	RespondOK(w, invitations)
	return nil
}

func (h InvitationHandler) CancelPending(w http.ResponseWriter, r *http.Request) error {
	bandID, err := GetBandID(r)
	if err != nil {
		return err
	}
	invitationID, err := GetIntParam(r, "id")
	if err != nil {
		return err
	}

	if err := h.InvitationService.CancelPendingInvitation(r.Context(), invitationID, bandID); err != nil {
		return mapInvitationError(err, "annulation de l'invitation")
	}

	RespondNoContent(w)
	return nil
}
