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

var (
	ErrAPITokenNotFound = errors.New("api token not found")
	// ErrSessionOutdated : la session date d'avant le dernier changement de mot de passe.
	ErrSessionOutdated = errors.New("session predates the last password change")
)

type APITokenRepository interface {
	Create(ctx context.Context, token *model.APIToken, sessionIssuedAt time.Time) error
	ListActiveByUserID(ctx context.Context, userID int) ([]model.APIToken, error)
	FindByHash(ctx context.Context, tokenHash string) (model.APIToken, error)
	Revoke(ctx context.Context, userID int, tokenID int) error
	TouchLastUsed(ctx context.Context, tokenID int) error
}

type PgAPITokenRepository struct {
	DB *pgxpool.Pool
}

// Create refuse une session émise avant le dernier changement de mot de passe. Le compte
// est verrouillé jusqu'à l'insertion : un changement simultané révoque ce token, ou le
// fait refuser.
func (r *PgAPITokenRepository) Create(ctx context.Context, token *model.APIToken, sessionIssuedAt time.Time) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var passwordChangedAt *time.Time
	err = tx.QueryRow(ctx, `SELECT password_changed_at FROM users WHERE id = $1 FOR SHARE`, token.UserID).Scan(&passwordChangedAt)
	if err != nil {
		return err
	}
	if auth.PredatesPasswordChange(sessionIssuedAt, passwordChangedAt) {
		return ErrSessionOutdated
	}

	query := `
		INSERT INTO api_tokens (user_id, name, token_hash, prefix, scopes, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, created_at
	`
	err = tx.QueryRow(ctx, query, token.UserID, token.Name, token.TokenHash, token.Prefix, token.Scopes, token.ExpiresAt).
		Scan(&token.ID, &token.CreatedAt)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ListActiveByUserID retourne les tokens non révoqués, expirés compris, du plus
// récent au plus ancien. Le hash n'est pas chargé.
func (r *PgAPITokenRepository) ListActiveByUserID(ctx context.Context, userID int) ([]model.APIToken, error) {
	query := `
		SELECT id, user_id, name, prefix, scopes, expires_at, last_used_at, created_at
		FROM api_tokens
		WHERE user_id = $1 AND revoked_at IS NULL
		ORDER BY created_at DESC, id DESC
	`
	rows, err := r.DB.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	tokens := make([]model.APIToken, 0)
	for rows.Next() {
		var t model.APIToken
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Scopes, &t.ExpiresAt, &t.LastUsedAt, &t.CreatedAt); err != nil {
			return nil, err
		}
		tokens = append(tokens, t)
	}
	return tokens, rows.Err()
}

// FindByHash retourne aussi les tokens expirés ou révoqués : c'est au service
// de décider de leur validité.
func (r *PgAPITokenRepository) FindByHash(ctx context.Context, tokenHash string) (model.APIToken, error) {
	query := `
		SELECT id, user_id, name, prefix, scopes, expires_at, last_used_at, revoked_at, created_at
		FROM api_tokens
		WHERE token_hash = $1
	`
	var t model.APIToken
	err := r.DB.QueryRow(ctx, query, tokenHash).
		Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.Scopes, &t.ExpiresAt, &t.LastUsedAt, &t.RevokedAt, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.APIToken{}, ErrAPITokenNotFound
	}
	return t, err
}

func (r *PgAPITokenRepository) Revoke(ctx context.Context, userID int, tokenID int) error {
	query := `UPDATE api_tokens SET revoked_at = NOW() WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`
	cmdTag, err := r.DB.Exec(ctx, query, tokenID, userID)
	if err != nil {
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrAPITokenNotFound
	}
	return nil
}

// TouchLastUsed met à jour last_used_at au plus une fois par minute, y compris
// quand plusieurs requêtes arrivent en même temps avec le même token.
func (r *PgAPITokenRepository) TouchLastUsed(ctx context.Context, tokenID int) error {
	query := `
		UPDATE api_tokens SET last_used_at = NOW()
		WHERE id = $1 AND (last_used_at IS NULL OR last_used_at <= NOW() - INTERVAL '1 minute')
	`
	_, err := r.DB.Exec(ctx, query, tokenID)
	return err
}
