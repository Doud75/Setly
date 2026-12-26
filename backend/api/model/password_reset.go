package model

import "time"

// PasswordResetTarget est le compte désigné par une demande. Email est vide s'il n'en a pas
// de confirmé.
type PasswordResetTarget struct {
	UserID   int
	Username string
	Email    string
}

// PasswordResetLink est un lien à enregistrer. Seul le hash du token est conservé. Email est
// l'adresse où il part, vide pour un lien créé sur le serveur.
type PasswordResetLink struct {
	UserID    int
	Email     string
	TokenHash string
	ExpiresAt time.Time
}

// PasswordReset consomme un lien et ouvre une session.
type PasswordReset struct {
	TokenHash        string
	NewHash          string
	SessionTokenHash string
	SessionExpiresAt time.Time
}

// PasswordResetResult porte l'email confirmé avant la réinitialisation.
type PasswordResetResult struct {
	PasswordResetTarget
	EmailRemoved bool
}
