package repository

import (
	"context"
	"errors"
	"setlist/api/model"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNoPendingEmail = errors.New("no email awaiting confirmation")
	// ErrInvalidEmailToken : lien inconnu, expiré, déjà utilisé ou remplacé.
	ErrInvalidEmailToken = errors.New("invalid email confirmation token")
	// ErrEmailTaken : l'adresse est déjà confirmée par un autre compte.
	ErrEmailTaken = errors.New("email already confirmed by another account")
)

type UserEmailRepository interface {
	GetStatus(ctx context.Context, userID int) (model.EmailStatus, error)
	SavePending(ctx context.Context, userID int, pending model.EmailConfirmation, sessionIssuedAt time.Time) error
	RenewPending(ctx context.Context, userID int, pending model.EmailConfirmation, sessionIssuedAt time.Time) error
	Confirm(ctx context.Context, tokenHash string) (model.EmailChange, error)
	Remove(ctx context.Context, userID int, sessionIssuedAt time.Time) (model.EmailChange, error)
}

type PgUserEmailRepository struct {
	DB *pgxpool.Pool
}

// GetStatus ignore une demande expirée, qui attend d'être supprimée.
func (r *PgUserEmailRepository) GetStatus(ctx context.Context, userID int) (model.EmailStatus, error) {
	var status model.EmailStatus
	query := `
		SELECT u.email, c.email, u.email IS NOT NULL AND u.password_set_by_admin
		FROM users u
		LEFT JOIN email_confirmations c ON c.user_id = u.id AND c.expires_at > NOW()
		WHERE u.id = $1`
	err := r.DB.QueryRow(ctx, query, userID).Scan(&status.Email, &status.Pending, &status.RemovedOnPasswordChange)
	return status, err
}

// SavePending remplace la demande précédente du compte. Elle refuse une session émise
// avant le dernier changement de mot de passe. Voir requireCurrentSession.
func (r *PgUserEmailRepository) SavePending(ctx context.Context, userID int, pending model.EmailConfirmation, sessionIssuedAt time.Time) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := requireCurrentSession(ctx, tx, userID, sessionIssuedAt); err != nil {
		return err
	}
	query := `
		INSERT INTO email_confirmations (user_id, email, token_hash, expires_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE
		SET email = EXCLUDED.email, token_hash = EXCLUDED.token_hash, expires_at = EXCLUDED.expires_at`
	if _, err := tx.Exec(ctx, query, userID, pending.Email, pending.TokenHash, pending.ExpiresAt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RenewPending donne un nouveau token à la demande en cours, si elle porte toujours sur
// cette adresse. Même contrôle de session que SavePending.
func (r *PgUserEmailRepository) RenewPending(ctx context.Context, userID int, pending model.EmailConfirmation, sessionIssuedAt time.Time) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := requireCurrentSession(ctx, tx, userID, sessionIssuedAt); err != nil {
		return err
	}
	query := `
		UPDATE email_confirmations SET token_hash = $1, expires_at = $2
		WHERE user_id = $3 AND email = $4 AND expires_at > NOW()`
	cmdTag, err := tx.Exec(ctx, query, pending.TokenHash, pending.ExpiresAt, userID, pending.Email)
	if err != nil {
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrNoPendingEmail
	}
	return tx.Commit(ctx)
}

// Confirm consomme la demande et remplace l'email du compte. Le compte est verrouillé
// avant la demande, dans le même ordre que ChangePassword. En cas d'erreur, rien ne change.
//
// L'index unique garantit l'unicité, mais PostgreSQL journalise l'adresse quand il refuse une
// écriture. Les confirmations d'une même adresse passent donc une par une, et l'adresse est
// cherchée avant d'être écrite.
func (r *PgUserEmailRepository) Confirm(ctx context.Context, tokenHash string) (model.EmailChange, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return model.EmailChange{}, err
	}
	defer tx.Rollback(ctx)

	var userID int
	err = tx.QueryRow(ctx, `SELECT user_id FROM email_confirmations WHERE token_hash = $1`, tokenHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.EmailChange{}, ErrInvalidEmailToken
	}
	if err != nil {
		return model.EmailChange{}, err
	}
	change, err := lockUserEmail(ctx, tx, userID)
	if errors.Is(err, pgx.ErrNoRows) { // compte supprimé entre-temps
		return model.EmailChange{}, ErrInvalidEmailToken
	}
	if err != nil {
		return model.EmailChange{}, err
	}

	// Relue sous le verrou : la demande a pu être utilisée, remplacée ou supprimée.
	deleteQuery := `
		DELETE FROM email_confirmations
		WHERE user_id = $1 AND token_hash = $2 AND expires_at > NOW()
		RETURNING email`
	err = tx.QueryRow(ctx, deleteQuery, userID, tokenHash).Scan(&change.NewEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.EmailChange{}, ErrInvalidEmailToken
	}
	if err != nil {
		return model.EmailChange{}, err
	}

	// Dans une instruction à part : la suivante voit alors ce que l'autre transaction a validé.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('user-email:' || LOWER($1::text), 0))`, change.NewEmail); err != nil {
		return model.EmailChange{}, err
	}
	var taken bool
	takenQuery := `SELECT EXISTS (SELECT 1 FROM users WHERE LOWER(email) = LOWER($1) AND id <> $2)`
	if err := tx.QueryRow(ctx, takenQuery, change.NewEmail, userID).Scan(&taken); err != nil {
		return model.EmailChange{}, err
	}
	if taken {
		return model.EmailChange{}, ErrEmailTaken
	}

	if _, err := tx.Exec(ctx, `UPDATE users SET email = $1 WHERE id = $2`, change.NewEmail, userID); err != nil {
		var pgErr *pgconn.PgError
		// Filet : une écriture qui n'est pas passée par ce verrou.
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return model.EmailChange{}, ErrEmailTaken
		}
		return model.EmailChange{}, err
	}
	// Un lien envoyé à l'ancienne adresse ne doit plus servir.
	if err := deletePasswordReset(ctx, tx, userID); err != nil {
		return model.EmailChange{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.EmailChange{}, err
	}
	return change, nil
}

// Remove supprime l'email confirmé, la demande en attente et le lien de réinitialisation. Sans effet s'il n'y en a pas.
func (r *PgUserEmailRepository) Remove(ctx context.Context, userID int, sessionIssuedAt time.Time) (model.EmailChange, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return model.EmailChange{}, err
	}
	defer tx.Rollback(ctx)

	change, err := lockUserEmail(ctx, tx, userID)
	if err != nil {
		return model.EmailChange{}, err
	}
	if err := requireCurrentSession(ctx, tx, userID, sessionIssuedAt); err != nil {
		return model.EmailChange{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET email = NULL WHERE id = $1`, userID); err != nil {
		return model.EmailChange{}, err
	}
	if err := deletePendingEmail(ctx, tx, userID); err != nil {
		return model.EmailChange{}, err
	}
	if err := deletePasswordReset(ctx, tx, userID); err != nil {
		return model.EmailChange{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.EmailChange{}, err
	}
	return change, nil
}

// CleanExpired supprime les demandes dont le lien n'est plus valable.
func (r *PgUserEmailRepository) CleanExpired(ctx context.Context) error {
	_, err := r.DB.Exec(ctx, `DELETE FROM email_confirmations WHERE expires_at < NOW()`)
	return err
}

// lockUserEmail prend le même verrou que lockUserSessions et lit l'état avant modification.
func lockUserEmail(ctx context.Context, tx pgx.Tx, userID int) (model.EmailChange, error) {
	change := model.EmailChange{UserID: userID}
	query := `SELECT username, COALESCE(email, '') FROM users WHERE id = $1 FOR NO KEY UPDATE`
	err := tx.QueryRow(ctx, query, userID).Scan(&change.Username, &change.PreviousEmail)
	return change, err
}

func deletePendingEmail(ctx context.Context, tx pgx.Tx, userID int) error {
	_, err := tx.Exec(ctx, `DELETE FROM email_confirmations WHERE user_id = $1`, userID)
	return err
}
