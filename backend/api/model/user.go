package model

import "time"

// PasswordHash est vide pour un compte sans mot de passe (NULL en base).
type User struct {
	ID           int       `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	// HasEmail n'est chargé que par InfoRepository.
	HasEmail bool `json:"-"`
}

func (u User) HasPassword() bool {
	return u.PasswordHash != ""
}

type BandMember struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// PasswordChange décrit un changement de mot de passe et la session à ouvrir ensuite.
type PasswordChange struct {
	UserID int
	// CurrentHash est le hash vérifié par l'appelant, vide pour un compte sans mot de passe.
	CurrentHash string
	NewHash     string
	// PresentedTokenHash est celui du refresh token de l'appareil, vide s'il n'en présente pas.
	PresentedTokenHash string
	SessionTokenHash   string
	SessionExpiresAt   time.Time
}
