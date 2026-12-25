package service

import (
	"context"
	"errors"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/auth"
	"time"
)

type AuthService struct {
	UserRepo         repository.UserRepository
	RefreshTokenRepo repository.RefreshTokenRepository
	JWTSecret        string
}

type RefreshTokenResponse struct {
	Token        string       `json:"token"`
	RefreshToken string       `json:"refresh_token"`
	Bands        []model.Band `json:"bands"`
}

func (s AuthService) RefreshAccessToken(ctx context.Context, refreshToken string) (*RefreshTokenResponse, error) {
	tokenHash, err := auth.HashRefreshToken(refreshToken)
	if err != nil {
		return nil, err
	}

	storedToken, err := s.RefreshTokenRepo.FindRefreshToken(ctx, tokenHash)
	if err != nil {
		return nil, errors.New("refresh token not found")
	}

	if time.Now().After(storedToken.ExpiresAt) {
		s.RefreshTokenRepo.DeleteRefreshToken(ctx, tokenHash)
		return nil, errors.New("refresh token expired")
	}

	if storedToken.ReplacedAt != nil && time.Since(*storedToken.ReplacedAt) > auth.RefreshTokenGracePeriod {
		s.RefreshTokenRepo.DeleteRefreshToken(ctx, tokenHash)
		return nil, errors.New("refresh token already used")
	}

	userID := storedToken.UserID

	// Lu avant la rotation : un échec ici ne doit pas consommer le token du client.
	bands, err := s.UserRepo.FindBandsByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	newAccessToken, err := auth.GenerateJWT(s.JWTSecret, userID)
	if err != nil {
		return nil, err
	}

	newRefreshToken, err := auth.GenerateRefreshToken()
	if err != nil {
		return nil, err
	}

	newRefreshTokenHash, err := auth.HashRefreshToken(newRefreshToken)
	if err != nil {
		return nil, err
	}

	newExpiresAt := time.Now().Add(auth.RefreshTokenDuration)
	err = s.RefreshTokenRepo.RotateRefreshToken(ctx, userID, tokenHash, newRefreshTokenHash, newExpiresAt)
	if err != nil {
		return nil, err
	}

	return &RefreshTokenResponse{
		Token:        newAccessToken,
		RefreshToken: newRefreshToken,
		Bands:        bands,
	}, nil
}

func (s AuthService) RevokeRefreshToken(ctx context.Context, refreshToken string, userID int) error {
	hash, err := auth.HashRefreshToken(refreshToken)
	if err != nil {
		return err
	}

	storedToken, err := s.RefreshTokenRepo.FindRefreshToken(ctx, hash)
	if err != nil {
		return err
	}
	if storedToken.UserID != userID {
		return errors.New("refresh token does not belong to user")
	}

	return s.RefreshTokenRepo.DeleteRefreshToken(ctx, hash)
}

func (s AuthService) RevokeAllUserTokens(ctx context.Context, userID int) error {
	return s.RefreshTokenRepo.DeleteAllUserTokens(ctx, userID)
}
