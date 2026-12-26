// Package mailer envoie des emails en texte brut.
package mailer

import (
	"context"
	"errors"
)

// ErrNotSent : le message n'a pas été remis au serveur d'envoi.
var ErrNotSent = errors.New("email not sent")

// Message est un email en texte brut. To est une adresse seule, sans nom.
type Message struct {
	To      string
	Subject string
	Body    string
}

// Sender retourne des erreurs qui enveloppent ErrNotSent. Leur texte peut être journalisé :
// il ne contient ni adresse, ni contenu, ni identifiant, ni réponse du serveur.
type Sender interface {
	Send(ctx context.Context, message Message) error
	// Rehearse fait le même échange que Send jusqu'au destinataire compris, puis abandonne :
	// aucun email ne part.
	Rehearse(ctx context.Context, to string) error
}
