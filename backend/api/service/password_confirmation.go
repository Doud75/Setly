package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/auth"
	"setlist/cache"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// Une session volée ne doit pas permettre de deviner le mot de passe.
	maxPasswordAttempts    = 5
	passwordAttemptsWindow = 15 * time.Minute

	googleConfirmationTTL = 10 * time.Minute
)

// ConfirmedAction est l'action qu'une confirmation par Google autorise, et elle seule.
type ConfirmedAction string

const (
	ActionSetPassword ConfirmedAction = "password"
	ActionAddPasskey  ConfirmedAction = "passkey"
	ActionChangeEmail ConfirmedAction = "email"
)

var (
	ErrTooManyAttempts = errors.New("too many wrong passwords")
	// ErrGoogleConfirmationRequired : confirmation absente, expirée, déjà utilisée, ou obtenue
	// pour un autre compte ou une autre action.
	ErrGoogleConfirmationRequired = errors.New("google confirmation required")
)

// PasswordConfirmationPayload accompagne une action sensible sur le compte. Un compte sans
// mot de passe laisse CurrentPassword vide.
type PasswordConfirmationPayload struct {
	CurrentPassword string `json:"current_password"`
}

// AccountConfirmationPayload accompagne une action qui donnerait un accès durable au compte.
// GoogleConfirmation remplace le mot de passe d'un compte qui n'en a pas.
type AccountConfirmationPayload struct {
	PasswordConfirmationPayload
	GoogleConfirmation string `json:"google_confirmation"`
}

// googleConfirmation est ce que le serveur retient d'un passage réussi par Google.
type googleConfirmation struct {
	UserID int             `json:"user_id"`
	Action ConfirmedAction `json:"action"`
}

// confirmAccount exige le mot de passe du compte ou, s'il n'en a pas, une confirmation par
// Google obtenue pour cette action. Elle est consommée : valider le reste de la demande avant.
func confirmAccount(ctx context.Context, users repository.UserRepository, client *redis.Client, userID int, action ConfirmedAction, payload AccountConfirmationPayload) (model.User, error) {
	user, err := confirmPassword(ctx, users, client, userID, payload.CurrentPassword)
	if err != nil || user.HasPassword() {
		return user, err
	}
	if payload.GoogleConfirmation == "" {
		return model.User{}, ErrGoogleConfirmationRequired
	}
	value, found, err := cache.Take(ctx, client, googleConfirmationKey(payload.GoogleConfirmation))
	if err != nil {
		return model.User{}, err
	}
	if !found {
		return model.User{}, ErrGoogleConfirmationRequired
	}
	var confirmation googleConfirmation
	if err := json.Unmarshal([]byte(value), &confirmation); err != nil {
		return model.User{}, err
	}
	if confirmation != (googleConfirmation{UserID: userID, Action: action}) {
		return model.User{}, ErrGoogleConfirmationRequired
	}
	return user, nil
}

func storeGoogleConfirmation(ctx context.Context, client *redis.Client, confirmation googleConfirmation) (string, error) {
	value, err := json.Marshal(confirmation)
	if err != nil {
		return "", err
	}
	token := rand.Text()
	return token, cache.Store(ctx, client, googleConfirmationKey(token), string(value), googleConfirmationTTL)
}

func googleConfirmationKey(token string) string {
	return "oauth:confirmation:" + sha256Hex(token)
}

// confirmPassword retourne le compte, et laisse passer celui qui n'a pas de mot de passe.
// L'essai est compté par compte, quelles que soient l'IP et l'action, et avant la
// vérification : des requêtes simultanées ne dépassent pas la limite. Sans Redis, elle
// échoue plutôt que de ne rien compter.
func confirmPassword(ctx context.Context, users repository.UserRepository, client *redis.Client, userID int, password string) (model.User, error) {
	user, err := users.FindUserByID(ctx, userID)
	if err != nil {
		return model.User{}, mapNotFound(err, ErrUserNotFound)
	}
	if !user.HasPassword() {
		return user, nil
	}

	key := fmt.Sprintf("identity:password-attempts:%d", userID)
	attempts, err := cache.Count(ctx, client, key, passwordAttemptsWindow)
	if err != nil {
		return model.User{}, err
	}
	if attempts > maxPasswordAttempts {
		return model.User{}, ErrTooManyAttempts
	}
	if !auth.CheckPasswordHash(password, user.PasswordHash) {
		return model.User{}, ErrWrongCurrentPassword
	}
	cache.Delete(ctx, client, key)
	return user, nil
}
