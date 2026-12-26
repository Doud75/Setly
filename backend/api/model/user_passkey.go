package model

import "time"

// Passkey est ce que le titulaire du compte voit de sa passkey.
type Passkey struct {
	ID         int        `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	// Jamais envoyé ni journalisé.
	Credential PasskeyCredential `json:"-"`
}

// PasskeyCredential est ce que la vérification d'une passkey a besoin de retenir.
// SignCount reste à 0 pour une passkey synchronisée entre appareils ; BackupEligible ne
// change jamais, BackupState suit la dernière connexion.
type PasskeyCredential struct {
	ID             []byte
	PublicKey      []byte
	SignCount      uint32
	Transports     []string
	AAGUID         []byte
	BackupEligible bool
	BackupState    bool
}

// PasskeyOwner désigne le compte d'une passkey. UserHandle est l'identifiant que ce compte
// présente aux appareils.
type PasskeyOwner struct {
	UserID     int
	UserHandle []byte
	Passkey    Passkey
}
