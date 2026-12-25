package model

import "time"

const ProviderGoogle = "google"

// ExternalIdentity est une identité vérifiée par un fournisseur. Seul
// ProviderUserID la désigne ; Email est informatif et peut être vide.
type ExternalIdentity struct {
	Provider       string
	ProviderUserID string
	Email          string
}

// UserIdentity relie un compte à une identité externe. L'identifiant chez le
// fournisseur n'est pas chargé : aucun appelant n'en a besoin.
type UserIdentity struct {
	Provider  string    `json:"provider"`
	Email     *string   `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}
