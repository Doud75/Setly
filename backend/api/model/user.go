package model

import "time"

// PasswordHash est vide pour un compte sans mot de passe (NULL en base).
type User struct {
	ID           int       `json:"id"`
	Username     string    `json:"username"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
}

func (u User) HasPassword() bool {
	return u.PasswordHash != ""
}

type BandMember struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}
