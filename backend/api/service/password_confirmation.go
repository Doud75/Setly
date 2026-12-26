package service

import (
	"context"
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
)

var ErrTooManyAttempts = errors.New("too many wrong passwords")

// PasswordConfirmationPayload accompagne une action sensible sur le compte. Un compte sans
// mot de passe laisse CurrentPassword vide.
type PasswordConfirmationPayload struct {
	CurrentPassword string `json:"current_password"`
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
