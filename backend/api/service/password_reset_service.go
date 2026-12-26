package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/auth"
	"setlist/mailer"
	"time"
)

const (
	passwordResetTTL  = time.Hour
	passwordResetPath = "/reset-password"
	// Longueur maximale d'une adresse email, plus longue qu'un nom d'utilisateur.
	maxIdentifierLength = 254
)

// Limites propres aux réinitialisations : les confirmations d'adresse demandées par d'autres
// ne doivent pas empêcher le titulaire de récupérer son compte.
var (
	ipResetLimit      = emailLimit{"reset-ip", 20, time.Hour}
	accountResetLimit = emailLimit{"reset-account", 5, time.Hour}
	dailyResetLimit   = emailLimit{"reset-account-day", 10, 24 * time.Hour}
)

// PasswordResetService remplace un mot de passe oublié.
type PasswordResetService struct {
	Users  UserService
	Resets repository.PasswordResetRepository
	// Email est nil si l'envoi n'est pas activé : seuls les liens créés sur le serveur existent.
	Email *EmailService
	// PublicURL vient de la configuration, jamais de la requête. Voir ParsePublicURL.
	PublicURL string
}

type ForgotPasswordPayload struct {
	// Identifier est un nom d'utilisateur ou une adresse email.
	Identifier string `json:"identifier"`
}

type ResetPasswordPayload struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
}

// Request répond avant de chercher le compte : ni la réponse, ni sa durée ne disent s'il
// existe, s'il a un email ou si l'envoi a réussi. Seule la limite par IP est visible.
func (s PasswordResetService) Request(ctx context.Context, ip string, payload ForgotPasswordPayload) error {
	identifier := SanitizeString(payload.Identifier)
	if identifier == "" || len(identifier) > maxIdentifierLength {
		return &ValidationError{Msg: "saisissez votre nom d'utilisateur ou votre adresse email"}
	}
	exceeded, err := s.Email.exceeds(ctx, ipResetLimit, network(ip))
	if err != nil {
		return err
	}
	if exceeded {
		return ErrTooManyEmails
	}
	s.Email.inBackground(ctx, func(ctx context.Context) { s.sendLink(ctx, identifier) })
	return nil
}

func (s PasswordResetService) sendLink(ctx context.Context, identifier string) {
	target, err := s.Resets.FindTarget(ctx, identifier)
	if errors.Is(err, repository.ErrPasswordResetTarget) || (err == nil && target.Email == "") {
		return
	}
	if err != nil {
		log.Printf("[ERROR][password-reset] recherche du compte: %v", err)
		return
	}
	// Avant de remplacer le lien : au-delà d'une limite, le précédent reste valable.
	for _, limited := range []struct {
		limit emailLimit
		value string
	}{
		{accountResetLimit, fmt.Sprint(target.UserID)},
		{dailyResetLimit, fmt.Sprint(target.UserID)},
		{totalEmailLimit, ""},
	} {
		exceeded, err := s.Email.exceeds(ctx, limited.limit, limited.value)
		if err != nil || exceeded {
			log.Printf("[Warning][password-reset] compte %d: envoi refusé, limite %s (%v)", target.UserID, limited.limit.name, err)
			return
		}
	}
	link, err := s.createLink(ctx, target.UserID, target.Email)
	if err != nil {
		log.Printf("[ERROR][password-reset] compte %d: %v", target.UserID, err)
		return
	}
	s.Email.send(ctx, target.UserID, passwordResetMessage(target, link))
}

// CreateLink crée un lien pour un compte sans email. Réservé à la commande du serveur :
// aucune route ne doit l'appeler.
func (s PasswordResetService) CreateLink(ctx context.Context, username string) (string, error) {
	user, err := s.Users.UserRepo.FindUserByUsername(ctx, username)
	if err != nil {
		return "", mapNotFound(err, ErrUserNotFound)
	}
	return s.createLink(ctx, user.ID, "")
}

func (s PasswordResetService) createLink(ctx context.Context, userID int, email string) (string, error) {
	token := rand.Text()
	link := model.PasswordResetLink{UserID: userID, Email: email, TokenHash: sha256Hex(token), ExpiresAt: time.Now().Add(passwordResetTTL)}
	if err := s.Resets.Save(ctx, link); err != nil {
		return "", err
	}
	// Dans le fragment : le navigateur ne l'envoie à aucun serveur.
	return s.PublicURL + passwordResetPath + "#" + token, nil
}

// Reset définit le mot de passe et connecte l'appareil. Un mot de passe refusé ne consomme
// pas le lien.
func (s PasswordResetService) Reset(ctx context.Context, payload ResetPasswordPayload) (*AuthResponse, error) {
	reset := model.PasswordReset{TokenHash: sha256Hex(payload.Token), SessionExpiresAt: time.Now().Add(auth.RefreshTokenDuration)}
	userID, err := s.Resets.FindUserID(ctx, reset.TokenHash)
	if err != nil {
		return nil, err
	}
	if err := ValidatePassword(payload.NewPassword); err != nil {
		return nil, err
	}
	if reset.NewHash, err = auth.HashPassword(payload.NewPassword); err != nil {
		return nil, err
	}
	var refreshToken string
	if refreshToken, reset.SessionTokenHash, err = newRefreshToken(); err != nil {
		return nil, err
	}
	// Lu avant le changement : un échec ici ne doit rien modifier.
	bands, err := s.Users.UserRepo.FindBandsWithRoleByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	result, err := s.Resets.Reset(ctx, reset)
	if err != nil {
		return nil, err
	}
	log.Printf("[password-reset] compte %d: mot de passe réinitialisé", userID)
	if s.Email != nil && result.Email != "" {
		s.Email.inBackground(ctx, func(ctx context.Context) {
			s.Email.send(ctx, userID, passwordWasResetMessage(result))
		})
	}

	// Émis après le changement : il doit lui être postérieur.
	token, err := auth.GenerateJWT(s.Users.JWTSecret, userID)
	if err != nil {
		return nil, err
	}
	return newAuthResponse(token, refreshToken, bands), nil
}

func passwordResetMessage(target model.PasswordResetTarget, link string) mailer.Message {
	return mailer.Message{
		To:      target.Email,
		Subject: "Choisissez un nouveau mot de passe",
		Body: fmt.Sprintf(`Bonjour,

Quelqu'un a demandé un nouveau mot de passe pour le compte Setly « %s ».

Pour le choisir, ouvrez ce lien :
%s

Ce lien est valable 1 heure et ne sert qu'une fois. Il remplace le précédent. Ne le transmettez à personne : il donne accès à votre compte.

Si vous n'avez rien demandé, ignorez cet email : votre mot de passe ne change pas.

Setly
`, target.Username, link),
	}
}

func passwordWasResetMessage(result model.PasswordResetResult) mailer.Message {
	removed := ""
	if result.EmailRemoved {
		removed = `
Ce compte avait été créé par un administrateur de groupe : par sécurité, cette adresse email n'y est plus liée. Vous pouvez l'ajouter de nouveau depuis « Mon Compte ».
`
	}
	return mailer.Message{
		To:      result.Email,
		Subject: "Votre mot de passe a été modifié",
		Body: fmt.Sprintf(`Bonjour,

Le mot de passe du compte Setly « %s » vient d'être remplacé avec un lien de réinitialisation. Tous les autres appareils ont été déconnectés et les tokens d'accès API révoqués.
%s
Si c'est vous, vérifiez dans « Mon Compte » que le compte Google et les passkeys affichés sont les vôtres : ils permettent toujours de se connecter.

Sinon, quelqu'un d'autre a pu lire vos emails : changez d'abord le mot de passe de votre messagerie, puis demandez un nouveau lien depuis la page de connexion de Setly.

Setly
`, result.Username, removed),
	}
}
