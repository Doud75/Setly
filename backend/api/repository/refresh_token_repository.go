package repository

import (
	"context"
	"errors"
	"setlist/api/model"
	"setlist/auth"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrRefreshTokenRevoked signale un token supprimé entre sa lecture et sa rotation.
var ErrRefreshTokenRevoked = errors.New("refresh token revoked")

type RefreshTokenRepository interface {
	StoreRefreshToken(ctx context.Context, userID int, tokenHash string, expiresAt time.Time) error
	FindRefreshToken(ctx context.Context, tokenHash string) (model.RefreshToken, error)
	GetUserTokenHashes(ctx context.Context, userID int) ([]string, error)
	UpdateLastUsed(ctx context.Context, tokenHash string) error
	DeleteRefreshToken(ctx context.Context, tokenHash string) error
	DeleteAllUserTokens(ctx context.Context, userID int) error
	CreateUserSession(ctx context.Context, userID int, tokenHash string, expiresAt time.Time) error
	CreatePasswordSession(ctx context.Context, userID int, passwordHash string, tokenHash string, expiresAt time.Time) error
	RotateRefreshToken(ctx context.Context, userID int, oldHash string, newHash string, expiresAt time.Time) error
	CleanExpiredTokens(ctx context.Context) error
	GetAllValidTokens(ctx context.Context) ([]model.RefreshToken, error)
}

type PgRefreshTokenRepository struct {
	DB *pgxpool.Pool
}

func (r *PgRefreshTokenRepository) StoreRefreshToken(ctx context.Context, userID int, tokenHash string, expiresAt time.Time) error {
	query := `INSERT INTO refresh_tokens (user_id, token_hash, expires_at) VALUES ($1, $2, $3)`
	_, err := r.DB.Exec(ctx, query, userID, tokenHash, expiresAt)
	return err
}

func (r *PgRefreshTokenRepository) FindRefreshToken(ctx context.Context, tokenHash string) (model.RefreshToken, error) {
	var token model.RefreshToken
	query := `SELECT user_id, token_hash, expires_at, replaced_at FROM refresh_tokens WHERE token_hash = $1`
	err := r.DB.QueryRow(ctx, query, tokenHash).Scan(&token.UserID, &token.TokenHash, &token.ExpiresAt, &token.ReplacedAt)
	return token, err
}

func (r *PgRefreshTokenRepository) GetUserTokenHashes(ctx context.Context, userID int) ([]string, error) {
	query := `SELECT token_hash FROM refresh_tokens WHERE user_id = $1`
	rows, err := r.DB.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hashes []string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}
		hashes = append(hashes, hash)
	}
	return hashes, rows.Err()
}

func (r *PgRefreshTokenRepository) UpdateLastUsed(ctx context.Context, tokenHash string) error {
	query := `UPDATE refresh_tokens SET last_used_at = NOW() WHERE token_hash = $1`
	_, err := r.DB.Exec(ctx, query, tokenHash)
	return err
}

func (r *PgRefreshTokenRepository) DeleteRefreshToken(ctx context.Context, tokenHash string) error {
	query := `DELETE FROM refresh_tokens WHERE token_hash = $1`
	_, err := r.DB.Exec(ctx, query, tokenHash)
	return err
}

func (r *PgRefreshTokenRepository) DeleteAllUserTokens(ctx context.Context, userID int) error {
	query := `DELETE FROM refresh_tokens WHERE user_id = $1`
	_, err := r.DB.Exec(ctx, query, userID)
	return err
}

// CreateUserSession ouvre une session sans invalider celles des autres appareils.
func (r *PgRefreshTokenRepository) CreateUserSession(ctx context.Context, userID int, tokenHash string, expiresAt time.Time) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := lockUserSessions(ctx, tx, userID); err != nil {
		return err
	}
	if err := insertSession(ctx, tx, userID, tokenHash, expiresAt); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// CreatePasswordSession ouvre une session après une connexion par mot de passe. Elle
// retourne ErrPasswordChanged si passwordHash, vérifié par l'appelant, n'est plus celui
// du compte : la session échapperait sinon à la fermeture faite par le changement.
func (r *PgRefreshTokenRepository) CreatePasswordSession(ctx context.Context, userID int, passwordHash string, tokenHash string, expiresAt time.Time) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := lockUserSessions(ctx, tx, userID); err != nil {
		return err
	}

	var unchanged bool
	query := `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1 AND password_hash = $2)`
	if err := tx.QueryRow(ctx, query, userID, passwordHash).Scan(&unchanged); err != nil {
		return err
	}
	if !unchanged {
		return ErrPasswordChanged
	}

	if err := insertSession(ctx, tx, userID, tokenHash, expiresAt); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// isUsableRefreshToken indique si le token appartient au compte et serait accepté par un
// renouvellement. À appeler sous le verrou de lockUserSessions.
func isUsableRefreshToken(ctx context.Context, tx pgx.Tx, userID int, tokenHash string) (bool, error) {
	var token model.RefreshToken
	query := `SELECT expires_at, replaced_at FROM refresh_tokens WHERE token_hash = $1 AND user_id = $2`
	err := tx.QueryRow(ctx, query, tokenHash, userID).Scan(&token.ExpiresAt, &token.ReplacedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return auth.CheckRefreshToken(token.ExpiresAt, token.ReplacedAt) == nil, nil
}

// RotateRefreshToken marque l'ancien token comme remplacé et insère son successeur.
// Un second usage pendant le délai de grâce conserve la première date de remplacement.
func (r *PgRefreshTokenRepository) RotateRefreshToken(ctx context.Context, userID int, oldHash string, newHash string, expiresAt time.Time) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := lockUserSessions(ctx, tx, userID); err != nil {
		return err
	}

	markQuery := `
		UPDATE refresh_tokens
		SET replaced_at = COALESCE(replaced_at, NOW()), last_used_at = NOW()
		WHERE token_hash = $1 AND user_id = $2`
	tag, err := tx.Exec(ctx, markQuery, oldHash, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRefreshTokenRevoked
	}

	if err := insertSession(ctx, tx, userID, newHash, expiresAt); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// lockUserSessions sérialise les créations de session d'un même utilisateur : sans ce
// verrou, deux transactions concurrentes ne verraient pas le token de l'autre et
// pourraient dépasser la limite.
func lockUserSessions(ctx context.Context, tx pgx.Tx, userID int) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID)
	return err
}

// insertSession ajoute un token actif puis évince les sessions les moins récemment
// utilisées au-delà de la limite. Les tokens remplacés ne comptent pas.
// clock_timestamp() et non NOW() : NOW() date du début de la transaction, donc une session
// ayant attendu le verrou paraîtrait plus ancienne que celles créées entre-temps et
// pourrait s'évincer elle-même.
func insertSession(ctx context.Context, tx pgx.Tx, userID int, tokenHash string, expiresAt time.Time) error {
	insertQuery := `
		INSERT INTO refresh_tokens (user_id, token_hash, expires_at, created_at, last_used_at)
		VALUES ($1, $2, $3, clock_timestamp(), clock_timestamp())`
	if _, err := tx.Exec(ctx, insertQuery, userID, tokenHash, expiresAt); err != nil {
		return err
	}

	evictQuery := `
		DELETE FROM refresh_tokens
		WHERE id IN (
			SELECT id FROM refresh_tokens
			WHERE user_id = $1 AND replaced_at IS NULL
			ORDER BY COALESCE(last_used_at, created_at) DESC, id DESC
			OFFSET $2
		)`
	_, err := tx.Exec(ctx, evictQuery, userID, auth.MaxUserSessions)
	return err
}

func (r *PgRefreshTokenRepository) CleanExpiredTokens(ctx context.Context) error {
	query := `
		DELETE FROM refresh_tokens
		WHERE expires_at < NOW()
		OR replaced_at < NOW() - make_interval(secs => $1)`
	_, err := r.DB.Exec(ctx, query, auth.RefreshTokenGracePeriod.Seconds())
	return err
}

func (r *PgRefreshTokenRepository) GetAllValidTokens(ctx context.Context) ([]model.RefreshToken, error) {
	var tokens []model.RefreshToken
	query := `SELECT user_id, token_hash, expires_at FROM refresh_tokens WHERE expires_at > NOW() AND replaced_at IS NULL`
	rows, err := r.DB.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var token model.RefreshToken
		if err := rows.Scan(&token.UserID, &token.TokenHash, &token.ExpiresAt); err != nil {
			return nil, err
		}
		tokens = append(tokens, token)
	}
	return tokens, rows.Err()
}
