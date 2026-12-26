package repository

import (
	"context"
	"errors"
	"setlist/api/model"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrInvalidPasswordReset : lien inconnu, expiré, déjà utilisé ou remplacé.
	ErrInvalidPasswordReset = errors.New("invalid password reset token")
	// ErrPasswordResetTarget : compte inconnu, ou dont l'email a changé entre-temps.
	ErrPasswordResetTarget = errors.New("no such account to reset")
)

type PasswordResetRepository interface {
	FindTarget(ctx context.Context, identifier string) (model.PasswordResetTarget, error)
	Save(ctx context.Context, link model.PasswordResetLink) error
	FindUserID(ctx context.Context, tokenHash string) (int, error)
	Reset(ctx context.Context, reset model.PasswordReset) (model.PasswordResetResult, error)
}

type PgPasswordResetRepository struct {
	DB *pgxpool.Pool
}

// FindTarget cherche un compte par son nom ou son email confirmé. L'email passe d'abord : sinon,
// prendre l'adresse d'un autre comme nom d'utilisateur détournerait ses demandes.
func (r *PgPasswordResetRepository) FindTarget(ctx context.Context, identifier string) (model.PasswordResetTarget, error) {
	var target model.PasswordResetTarget
	query := `
		SELECT id, username, COALESCE(email, '') FROM users
		WHERE username = $1 OR LOWER(email) = LOWER($1)
		ORDER BY (LOWER(email) = LOWER($1)) IS TRUE DESC
		LIMIT 1`
	err := r.DB.QueryRow(ctx, query, identifier).Scan(&target.UserID, &target.Username, &target.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		return target, ErrPasswordResetTarget
	}
	return target, err
}

// Save remplace le lien précédent du compte. Un lien envoyé par email n'est enregistré que si
// l'adresse est toujours celle du compte.
func (r *PgPasswordResetRepository) Save(ctx context.Context, link model.PasswordResetLink) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	account, err := lockUserEmail(ctx, tx, link.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPasswordResetTarget
	}
	if err != nil {
		return err
	}
	if link.Email != "" && link.Email != account.PreviousEmail {
		return ErrPasswordResetTarget
	}
	query := `
		INSERT INTO password_resets (user_id, token_hash, expires_at) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE
		SET token_hash = EXCLUDED.token_hash, expires_at = EXCLUDED.expires_at`
	if _, err := tx.Exec(ctx, query, link.UserID, link.TokenHash, link.ExpiresAt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FindUserID retourne le compte d'un lien encore valable, sans le consommer.
func (r *PgPasswordResetRepository) FindUserID(ctx context.Context, tokenHash string) (int, error) {
	var userID int
	err := r.DB.QueryRow(ctx, `SELECT user_id FROM password_resets WHERE token_hash = $1 AND expires_at > NOW()`, tokenHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidPasswordReset
	}
	return userID, err
}

// Reset consomme le lien, écrit le mot de passe, ferme les accès du compte et ouvre une
// session, dans une seule transaction. Le compte est verrouillé avant le lien, dans le même
// ordre que ChangePassword.
func (r *PgPasswordResetRepository) Reset(ctx context.Context, reset model.PasswordReset) (model.PasswordResetResult, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return model.PasswordResetResult{}, err
	}
	defer tx.Rollback(ctx)

	var userID int
	err = tx.QueryRow(ctx, `SELECT user_id FROM password_resets WHERE token_hash = $1`, reset.TokenHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.PasswordResetResult{}, ErrInvalidPasswordReset
	}
	if err != nil {
		return model.PasswordResetResult{}, err
	}
	account, err := lockUserEmail(ctx, tx, userID)
	if errors.Is(err, pgx.ErrNoRows) { // compte supprimé entre-temps
		return model.PasswordResetResult{}, ErrInvalidPasswordReset
	}
	if err != nil {
		return model.PasswordResetResult{}, err
	}

	// Sous le verrou : le lien a pu être utilisé, remplacé ou annulé.
	cmdTag, err := tx.Exec(ctx, `DELETE FROM password_resets WHERE user_id = $1 AND token_hash = $2 AND expires_at > NOW()`, userID, reset.TokenHash)
	if err != nil {
		return model.PasswordResetResult{}, err
	}
	if cmdTag.RowsAffected() == 0 {
		return model.PasswordResetResult{}, ErrInvalidPasswordReset
	}

	result := model.PasswordResetResult{PasswordResetTarget: model.PasswordResetTarget{UserID: userID, Username: account.Username, Email: account.PreviousEmail}}
	// Horloge du backend, lue sous le verrou. Voir ChangePassword.
	updateQuery := `UPDATE users SET ` + newPasswordColumns + ` WHERE id = $3 RETURNING email IS NULL`
	var withoutEmail bool
	if err := tx.QueryRow(ctx, updateQuery, reset.NewHash, time.Now(), userID).Scan(&withoutEmail); err != nil {
		return model.PasswordResetResult{}, err
	}
	result.EmailRemoved = withoutEmail && account.PreviousEmail != ""

	if err := closeAccountAccess(ctx, tx, userID); err != nil {
		return model.PasswordResetResult{}, err
	}
	if err := insertSession(ctx, tx, userID, reset.SessionTokenHash, reset.SessionExpiresAt); err != nil {
		return model.PasswordResetResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.PasswordResetResult{}, err
	}
	return result, nil
}

// CleanExpired supprime les liens qui ne sont plus valables.
func (r *PgPasswordResetRepository) CleanExpired(ctx context.Context) error {
	_, err := r.DB.Exec(ctx, `DELETE FROM password_resets WHERE expires_at < NOW()`)
	return err
}

func deletePasswordReset(ctx context.Context, tx pgx.Tx, userID int) error {
	_, err := tx.Exec(ctx, `DELETE FROM password_resets WHERE user_id = $1`, userID)
	return err
}
