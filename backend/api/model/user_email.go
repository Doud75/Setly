package model

import "time"

// EmailStatus décrit l'email de récupération d'un compte. Pending est l'adresse d'une
// demande de confirmation encore valable.
type EmailStatus struct {
	Email   *string `json:"email"`
	Pending *string `json:"pending_email"`
	// RemovedOnPasswordChange : compte créé par un admin. Voir newPasswordColumns.
	RemovedOnPasswordChange bool `json:"removed_on_password_change,omitempty"`
}

// EmailConfirmation est une demande en attente. Seul le hash du token est conservé.
type EmailConfirmation struct {
	Email     string
	TokenHash string
	ExpiresAt time.Time
}

// EmailChange est le résultat d'une confirmation ou d'un retrait. PreviousEmail est vide
// si le compte n'avait pas d'email confirmé, NewEmail après un retrait.
type EmailChange struct {
	UserID        int
	Username      string
	PreviousEmail string
	NewEmail      string
}
