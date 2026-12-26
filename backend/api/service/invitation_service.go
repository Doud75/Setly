package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"setlist/api/model"
	"setlist/api/repository"
	"time"
)

type InvitationService struct {
	InvitationRepo       repository.InvitationRepository
	MemberInvitationRepo repository.MemberInvitationRepository
	UserRepo             repository.UserRepository
}

func generateToken() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func (s InvitationService) CreateInvitation(ctx context.Context, bandID int, role string) (string, time.Time, error) {
	token, err := generateToken()
	if err != nil {
		return "", time.Time{}, err
	}

	if role == "" {
		role = "member"
	}

	expiresAt := time.Now().Add(72 * time.Hour)

	invitation := &model.Invitation{
		Token:     token,
		BandID:    bandID,
		Role:      role,
		ExpiresAt: expiresAt,
		MaxUses:   nil,
	}

	if err := s.InvitationRepo.Create(ctx, invitation); err != nil {
		return "", time.Time{}, err
	}

	return token, expiresAt, nil
}

func (s InvitationService) GetInvitationDetails(ctx context.Context, token string) (*model.InvitationDetail, error) {
	detail, err := s.InvitationRepo.GetByToken(ctx, token)
	if err != nil {
		return nil, err
	}

	if time.Now().After(detail.ExpiresAt) {
		return nil, repository.ErrInvitationExpired
	}

	return detail, nil
}

func (s InvitationService) AcceptInvitation(ctx context.Context, token string, userID int) (*model.InvitationDetail, error) {
	invitation, err := s.InvitationRepo.GetByToken(ctx, token)
	if err != nil {
		return nil, err
	}

	if time.Now().After(invitation.ExpiresAt) {
		return nil, repository.ErrInvitationExpired
	}

	isMember, err := s.UserRepo.IsUserInBand(ctx, userID, invitation.BandID)
	if err != nil {
		return nil, err
	}
	if isMember {
		return nil, ErrAlreadyBandMember
	}

	err = s.UserRepo.AddUserToBand(ctx, userID, invitation.BandID, invitation.Role)
	if errors.Is(err, repository.ErrAlreadyMember) {
		return nil, ErrAlreadyBandMember
	}
	if err != nil {
		return nil, err
	}

	return invitation, nil
}

func (s InvitationService) ListReceivedInvitations(ctx context.Context, userID int) ([]model.ReceivedInvitation, error) {
	return s.MemberInvitationRepo.ListByUserID(ctx, userID)
}

func (s InvitationService) AcceptReceivedInvitation(ctx context.Context, invitationID, userID int) (model.Band, error) {
	return s.MemberInvitationRepo.Accept(ctx, invitationID, userID)
}

func (s InvitationService) DeclineReceivedInvitation(ctx context.Context, invitationID, userID int) error {
	return s.MemberInvitationRepo.Decline(ctx, invitationID, userID)
}

func (s InvitationService) ListPendingInvitations(ctx context.Context, bandID int) ([]model.PendingInvitation, error) {
	return s.MemberInvitationRepo.ListByBandID(ctx, bandID)
}

func (s InvitationService) CancelPendingInvitation(ctx context.Context, invitationID, bandID int) error {
	return s.MemberInvitationRepo.Cancel(ctx, invitationID, bandID)
}
