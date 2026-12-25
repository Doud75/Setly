package model

import "time"

// ReceivedInvitation est ce que voit la personne invitée. InvitedBy est nil si le
// compte qui a invité n'existe plus.
type ReceivedInvitation struct {
	ID        int     `json:"id"`
	BandName  string  `json:"band_name"`
	InvitedBy *string `json:"invited_by"`
}

// PendingInvitation est ce que voient les admins du groupe.
type PendingInvitation struct {
	ID        int       `json:"id"`
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"created_at"`
}
