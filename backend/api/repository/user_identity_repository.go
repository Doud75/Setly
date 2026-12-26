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
	ErrIdentityNotFound = errors.New("identity not found")
	// ErrIdentityTaken : l'identité externe est déjà liée à un compte.
	ErrIdentityTaken = errors.New("identity already linked to an account")
	// ErrProviderAlreadyLinked : le compte a déjà une identité chez ce fournisseur.
	ErrProviderAlreadyLinked = errors.New("account already has an identity for this provider")
	ErrLastLoginMethod       = errors.New("cannot remove the last login method")
)

type UserIdentityRepository interface {
	FindUserID(ctx context.Context, provider, providerUserID string) (int, error)
	ListByUserID(ctx context.Context, userID int) ([]model.UserIdentity, error)
	CreateUserWithIdentity(ctx context.Context, username string, identity model.ExternalIdentity) (model.User, error)
	Link(ctx context.Context, userID int, identity model.ExternalIdentity, sessionIssuedAt time.Time) error
	Unlink(ctx context.Context, userID int, provider string) error
}

type PgUserIdentityRepository struct {
	DB *pgxpool.Pool
}

func (r *PgUserIdentityRepository) FindUserID(ctx context.Context, provider, providerUserID string) (int, error) {
	var userID int
	query := `SELECT user_id FROM user_identities WHERE provider = $1 AND provider_user_id = $2`
	err := r.DB.QueryRow(ctx, query, provider, providerUserID).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrIdentityNotFound
	}
	return userID, err
}

func (r *PgUserIdentityRepository) ListByUserID(ctx context.Context, userID int) ([]model.UserIdentity, error) {
	query := `SELECT provider, email, created_at FROM user_identities WHERE user_id = $1 ORDER BY provider`
	rows, err := r.DB.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	identities := make([]model.UserIdentity, 0)
	for rows.Next() {
		var identity model.UserIdentity
		if err := rows.Scan(&identity.Provider, &identity.Email, &identity.CreatedAt); err != nil {
			return nil, err
		}
		identities = append(identities, identity)
	}
	return identities, rows.Err()
}

// CreateUserWithIdentity crée un compte sans mot de passe et son identité dans la
// même transaction : une identité déjà prise ne laisse pas de compte orphelin.
func (r *PgUserIdentityRepository) CreateUserWithIdentity(ctx context.Context, username string, identity model.ExternalIdentity) (model.User, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return model.User{}, err
	}
	defer tx.Rollback(ctx)

	var user model.User
	query := `INSERT INTO users (username) VALUES ($1) RETURNING id, username, created_at`
	if err := tx.QueryRow(ctx, query, username).Scan(&user.ID, &user.Username, &user.CreatedAt); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return model.User{}, ErrDuplicateUsername
		}
		return model.User{}, err
	}

	if err := insertIdentity(ctx, tx, user.ID, identity); err != nil {
		return model.User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.User{}, err
	}
	return user, nil
}

// Link refuse une session émise avant le dernier changement de mot de passe. Voir
// requireCurrentSession.
func (r *PgUserIdentityRepository) Link(ctx context.Context, userID int, identity model.ExternalIdentity, sessionIssuedAt time.Time) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := requireCurrentSession(ctx, tx, userID, sessionIssuedAt); err != nil {
		return err
	}
	if err := insertIdentity(ctx, tx, userID, identity); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func insertIdentity(ctx context.Context, tx pgx.Tx, userID int, identity model.ExternalIdentity) error {
	query := `INSERT INTO user_identities (user_id, provider, provider_user_id, email) VALUES ($1, $2, $3, NULLIF($4, ''))`
	_, err := tx.Exec(ctx, query, userID, identity.Provider, identity.ProviderUserID, identity.Email)

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		if pgErr.ConstraintName == "user_identities_user_provider_key" {
			return ErrProviderAlreadyLinked
		}
		return ErrIdentityTaken
	}
	return err
}

// Unlink verrouille le compte : des déliaisons simultanées ne peuvent pas retirer
// chacune « l'avant-dernier » moyen de connexion.
func (r *PgUserIdentityRepository) Unlink(ctx context.Context, userID int, provider string) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var hasPassword bool
	err = tx.QueryRow(ctx, `SELECT password_hash IS NOT NULL FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&hasPassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrIdentityNotFound
	}
	if err != nil {
		return err
	}

	cmdTag, err := tx.Exec(ctx, `DELETE FROM user_identities WHERE user_id = $1 AND provider = $2`, userID, provider)
	if err != nil {
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrIdentityNotFound
	}

	if !hasPassword {
		var hasOther bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_identities WHERE user_id = $1)`, userID).Scan(&hasOther); err != nil {
			return err
		}
		if !hasOther {
			return ErrLastLoginMethod
		}
	}

	return tx.Commit(ctx)
}
