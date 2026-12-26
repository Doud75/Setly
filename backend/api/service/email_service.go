package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"net/url"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/cache"
	"setlist/mailer"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	emailTokenTTL    = 24 * time.Hour
	confirmEmailPath = "/confirm-email"
	// Borne une tâche en arrière-plan, délai du serveur SMTP compris.
	backgroundTimeout = 30 * time.Second
	// Durée minimale de la réponse à une demande acceptée, au-dessus d'un envoi habituel.
	// Voir deliver.
	minAnswerTime = 2 * time.Second
)

// Emails de confirmation permis par période. La limite par destinataire protège quelqu'un
// dont on saisirait l'adresse depuis plusieurs comptes ; la limite totale, la réputation du
// domaine d'envoi.
var (
	accountEmailLimit   = emailLimit{"account", 5, time.Hour}
	ipEmailLimit        = emailLimit{"ip", 20, time.Hour}
	totalEmailLimit     = emailLimit{"total", 200, time.Hour}
	recipientEmailLimit = emailLimit{"recipient", 10, 24 * time.Hour}
)

type emailLimit struct {
	name   string
	max    int64
	window time.Duration
}

var ErrTooManyEmails = errors.New("too many confirmation emails")

// EmailService gère l'email de récupération d'un compte. Il n'existe que si l'envoi
// d'emails est configuré.
type EmailService struct {
	Users  repository.UserRepository
	Emails repository.UserEmailRepository
	Sender mailer.Sender
	Redis  *redis.Client
	// PublicURL vient de la configuration, jamais de la requête. Voir ParsePublicURL.
	PublicURL string
	// Background lance une tâche sans l'attendre. Nil : dans une goroutine.
	Background func(task func())
	// Pause attend la durée donnée. Nil : une vraie attente.
	Pause func(ctx context.Context, d time.Duration)
}

// EmailRequester identifie l'appelant d'une demande de confirmation.
type EmailRequester struct {
	UserID          int
	SessionIssuedAt time.Time
	IP              string
}

type EmailPayload struct {
	Email string `json:"email"`
	AccountConfirmationPayload
}

type ConfirmEmailPayload struct {
	Token string `json:"token"`
}

// EmailRequestResponse : la demande est enregistrée même quand Sent est faux. Il suffit
// alors de la renvoyer.
type EmailRequestResponse struct {
	Sent bool `json:"sent"`
}

// ParsePublicURL retourne l'adresse du site sans « / » final.
func ParsePublicURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return "", errors.New("ORIGIN n'est pas l'adresse d'un site")
	}
	return parsed.String(), nil
}

func (s *EmailService) Status(ctx context.Context, userID int) (model.EmailStatus, error) {
	status, err := s.Emails.GetStatus(ctx, userID)
	return status, mapNotFound(err, ErrUserNotFound)
}

// Request demande la confirmation d'une adresse. Qu'un autre compte l'ait déjà confirmée
// ne change rien ici : seul le titulaire de l'adresse l'apprend, en ouvrant le lien.
func (s *EmailService) Request(ctx context.Context, by EmailRequester, payload EmailPayload) (EmailRequestResponse, error) {
	email := SanitizeString(payload.Email)
	if err := ValidateEmail(email); err != nil {
		return EmailRequestResponse{}, err
	}
	user, err := confirmAccount(ctx, s.Users, s.Redis, by.UserID, ActionChangeEmail, payload.AccountConfirmationPayload)
	if err != nil {
		return EmailRequestResponse{}, err
	}
	return s.deliver(ctx, by, user.Username, email, s.Emails.SavePending)
}

// Resend remplace le lien de la demande en attente. L'ancien ne peut pas être renvoyé :
// seul son hash est conservé.
func (s *EmailService) Resend(ctx context.Context, by EmailRequester) (EmailRequestResponse, error) {
	user, err := s.Users.FindUserByID(ctx, by.UserID)
	if err != nil {
		return EmailRequestResponse{}, mapNotFound(err, ErrUserNotFound)
	}
	status, err := s.Status(ctx, by.UserID)
	if err != nil {
		return EmailRequestResponse{}, err
	}
	if status.Pending == nil {
		return EmailRequestResponse{}, repository.ErrNoPendingEmail
	}
	return s.deliver(ctx, by, user.Username, *status.Pending, s.Emails.RenewPending)
}

// deliver enregistre la demande, l'envoie et attend le résultat. Quand le destinataire a déjà
// reçu trop d'emails, rien ne part mais la réponse est la même : un refus révélerait que
// d'autres comptes ont demandé cette adresse. Le serveur d'envoi est donc interrogé dans les
// deux cas (une panne se voit aussi), et la durée minimale masque la différence restante.
func (s *EmailService) deliver(ctx context.Context, by EmailRequester, username, email string, save savePending) (EmailRequestResponse, error) {
	started := time.Now()
	message, err := s.prepare(ctx, by, username, email, save)
	if err != nil && !errors.Is(err, errRecipientLimit) {
		return EmailRequestResponse{}, err
	}
	if err == nil {
		err = s.Sender.Send(ctx, message)
	} else {
		log.Printf("[Warning][email] compte %d: %v", by.UserID, err)
		err = s.Sender.Rehearse(ctx, email)
	}
	if err != nil {
		log.Printf("[ERROR][email] compte %d: %v", by.UserID, err)
	}
	s.pause(ctx, minAnswerTime-time.Since(started))
	return EmailRequestResponse{Sent: err == nil}, nil
}

func (s *EmailService) pause(ctx context.Context, d time.Duration) {
	if s.Pause != nil {
		s.Pause(ctx, d)
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// requestAtSignup enregistre et envoie la demande d'un compte qui vient d'être créé, sans
// attendre : ni un échec ni une limite ne se voient dans la réponse, durée comprise.
func (s *EmailService) requestAtSignup(ctx context.Context, by EmailRequester, username, email string) {
	s.inBackground(ctx, func(ctx context.Context) {
		message, err := s.prepare(ctx, by, username, email, s.Emails.SavePending)
		if err != nil {
			log.Printf("[Warning][email] compte %d, inscription: %v", by.UserID, err)
			return
		}
		s.send(ctx, by.UserID, message)
	})
}

// Confirm applique une demande. Son lien suffit : il s'ouvre sur n'importe quel appareil,
// connecté ou non.
func (s *EmailService) Confirm(ctx context.Context, payload ConfirmEmailPayload) error {
	change, err := s.Emails.Confirm(ctx, sha256Hex(payload.Token))
	if err != nil {
		return err
	}
	s.warnPreviousAddress(ctx, change)
	return nil
}

// Remove supprime l'email confirmé et la demande en attente.
func (s *EmailService) Remove(ctx context.Context, userID int, sessionIssuedAt time.Time, payload PasswordConfirmationPayload) error {
	if _, err := confirmPassword(ctx, s.Users, s.Redis, userID, payload.CurrentPassword); err != nil {
		return err
	}
	change, err := s.Emails.Remove(ctx, userID, sessionIssuedAt)
	if err != nil {
		return mapNotFound(err, ErrUserNotFound)
	}
	s.warnPreviousAddress(ctx, change)
	return nil
}

type savePending func(ctx context.Context, userID int, pending model.EmailConfirmation, sessionIssuedAt time.Time) error

// errRecipientLimit ne sort pas du service : l'appelant reçoit la réponse habituelle.
var errRecipientLimit = errors.New("too many emails for this recipient")

// prepare compte l'envoi, puis enregistre la demande avec un nouveau token. Dans cet
// ordre : au-delà d'une limite, la demande précédente reste valable. La limite par
// destinataire vient en dernier : elle ne compte que si les autres sont respectées.
func (s *EmailService) prepare(ctx context.Context, by EmailRequester, username, email string, save savePending) (mailer.Message, error) {
	for _, limited := range []struct {
		limit emailLimit
		value string
	}{
		{accountEmailLimit, fmt.Sprint(by.UserID)},
		{ipEmailLimit, network(by.IP)},
		{totalEmailLimit, ""},
		{recipientEmailLimit, mailbox(email)},
	} {
		exceeded, err := s.exceeds(ctx, limited.limit, limited.value)
		if err != nil {
			return mailer.Message{}, err
		}
		if !exceeded {
			continue
		}
		if limited.limit == recipientEmailLimit {
			return mailer.Message{}, errRecipientLimit
		}
		return mailer.Message{}, ErrTooManyEmails
	}

	token := rand.Text()
	pending := model.EmailConfirmation{Email: email, TokenHash: sha256Hex(token), ExpiresAt: time.Now().Add(emailTokenTTL)}
	if err := save(ctx, by.UserID, pending, by.SessionIssuedAt); err != nil {
		return mailer.Message{}, err
	}
	// Dans le fragment : le navigateur ne l'envoie à aucun serveur.
	return confirmationMessage(email, username, s.PublicURL+confirmEmailPath+"#"+token), nil
}

// exceeds compte un envoi et indique s'il dépasse la limite.
func (s *EmailService) exceeds(ctx context.Context, limit emailLimit, value string) (bool, error) {
	// Hachée : ni adresse email ni adresse IP dans les clés de Redis.
	key := "email:sends:" + limit.name + ":" + sha256Hex(value)
	count, err := cache.Count(ctx, s.Redis, key, limit.window)
	if err != nil {
		return false, err
	}
	if limit == totalEmailLimit && count == limit.max+1 { // une seule fois par période
		log.Printf("[ERROR][email] limite totale de %d emails par heure atteinte", limit.max)
	}
	return count > limit.max, nil
}

// network regroupe les adresses IPv6 d'un même client, qui dispose de tout un /64.
func network(ip string) string {
	address, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	address = address.Unmap().WithZone("")
	if address.Is6() {
		return netip.PrefixFrom(address, 64).Masked().String()
	}
	return address.String()
}

// mailbox regroupe les adresses qui arrivent dans la même boîte. Pour compter seulement :
// l'adresse enregistrée et utilisée reste celle saisie.
func mailbox(email string) string {
	local, domain, _ := strings.Cut(strings.ToLower(email), "@")
	if base, _, tagged := strings.Cut(local, "+"); tagged && base != "" {
		local = base
	}
	if domain == "gmail.com" || domain == "googlemail.com" {
		local, domain = strings.ReplaceAll(local, ".", ""), "gmail.com"
	}
	return local + "@" + domain
}

// send journalise l'échec, sans l'adresse.
func (s *EmailService) send(ctx context.Context, userID int, message mailer.Message) {
	if err := s.Sender.Send(ctx, message); err != nil {
		log.Printf("[ERROR][email] compte %d: %v", userID, err)
	}
}

// inBackground survit à la requête en cours.
func (s *EmailService) inBackground(ctx context.Context, run func(ctx context.Context)) {
	task := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), backgroundTimeout)
		defer cancel()
		run(ctx)
	}
	if s.Background == nil {
		go task()
		return
	}
	s.Background(task)
}

// warnPreviousAddress prévient l'adresse qui n'est plus celle du compte : son titulaire
// n'est peut-être pas à l'origine du changement.
func (s *EmailService) warnPreviousAddress(ctx context.Context, change model.EmailChange) {
	if change.PreviousEmail == "" || strings.EqualFold(change.PreviousEmail, change.NewEmail) {
		return
	}
	s.inBackground(ctx, func(ctx context.Context) {
		s.send(ctx, change.UserID, previousAddressMessage(change))
	})
}

func confirmationMessage(to, username, link string) mailer.Message {
	return mailer.Message{
		To:      to,
		Subject: "Confirmez votre adresse email",
		Body: fmt.Sprintf(`Bonjour,

Le compte Setly « %s » demande à utiliser cette adresse email.

Pour la confirmer, ouvrez ce lien puis cliquez sur le bouton :
%s

Ce lien est valable 24 heures et ne sert qu'une fois.

Si ce compte n'est pas le vôtre, ignorez cet email : sans votre confirmation, rien ne change.

Setly
`, username, link),
	}
}

func previousAddressMessage(change model.EmailChange) mailer.Message {
	action := "a été remplacée par une autre sur le"
	if change.NewEmail == "" {
		action = "a été retirée du"
	}
	return mailer.Message{
		To:      change.PreviousEmail,
		Subject: "Votre adresse email a changé",
		Body: fmt.Sprintf(`Bonjour,

Cette adresse email %s compte Setly « %s ». Elle n'est plus liée à ce compte.

Si vous êtes à l'origine de ce changement, vous n'avez rien à faire.

Sinon, quelqu'un d'autre a accès à votre compte : connectez-vous à Setly et changez votre mot de passe depuis « Mon Compte », ce qui déconnecte tous les autres appareils. Vérifiez ensuite l'adresse email indiquée au même endroit et retirez-la si ce n'est pas la vôtre : changer de mot de passe ne la retire pas.

Setly
`, action, change.Username),
	}
}
