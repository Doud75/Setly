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
	ErrPasskeyNotFound = errors.New("passkey not found")
	// ErrPasskeyTaken : cette passkey est déjà enregistrée, sur ce compte ou un autre.
	ErrPasskeyTaken    = errors.New("passkey already registered")
	ErrTooManyPasskeys = errors.New("too many passkeys")
	// ErrPasskeyCounter : le compteur de signatures recule. La passkey a pu être copiée.
	ErrPasskeyCounter = errors.New("passkey counter went backwards")
)

type UserPasskeyRepository interface {
	EnsureUserHandle(ctx context.Context, userID int, candidate []byte) ([]byte, error)
	ListByUserID(ctx context.Context, userID int) ([]model.Passkey, error)
	FindOwner(ctx context.Context, credentialID []byte) (model.PasskeyOwner, error)
	Create(ctx context.Context, userID int, passkey model.Passkey, limit int, sessionIssuedAt time.Time) (model.Passkey, error)
	RecordUse(ctx context.Context, passkeyID int, signCount uint32, backupState bool) error
	Rename(ctx context.Context, userID, passkeyID int, name string) error
	Delete(ctx context.Context, userID, passkeyID int, identitiesUsable bool, sessionIssuedAt time.Time) error
}

type PgUserPasskeyRepository struct {
	DB *pgxpool.Pool
}

// EnsureUserHandle retourne l'identifiant du compte pour les passkeys. candidate ne sert
// que s'il n'en a pas encore : des appels simultanés obtiennent tous le même.
func (r *PgUserPasskeyRepository) EnsureUserHandle(ctx context.Context, userID int, candidate []byte) ([]byte, error) {
	var handle []byte
	query := `
		UPDATE users SET passkey_user_handle = COALESCE(passkey_user_handle, $1)
		WHERE id = $2
		RETURNING passkey_user_handle`
	err := r.DB.QueryRow(ctx, query, candidate, userID).Scan(&handle)
	return handle, err
}

const passkeyColumns = `p.id, p.name, p.created_at, p.last_used_at, p.credential_id, p.public_key,
	p.sign_count, p.transports, p.aaguid, p.backup_eligible, p.backup_state`

func passkeyFields(p *model.Passkey) []any {
	c := &p.Credential
	return []any{&p.ID, &p.Name, &p.CreatedAt, &p.LastUsedAt, &c.ID, &c.PublicKey,
		&c.SignCount, &c.Transports, &c.AAGUID, &c.BackupEligible, &c.BackupState}
}

func (r *PgUserPasskeyRepository) ListByUserID(ctx context.Context, userID int) ([]model.Passkey, error) {
	query := `SELECT ` + passkeyColumns + ` FROM user_passkeys p WHERE p.user_id = $1 ORDER BY p.created_at, p.id`
	rows, err := r.DB.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	passkeys := make([]model.Passkey, 0)
	for rows.Next() {
		var passkey model.Passkey
		if err := rows.Scan(passkeyFields(&passkey)...); err != nil {
			return nil, err
		}
		passkeys = append(passkeys, passkey)
	}
	return passkeys, rows.Err()
}

func (r *PgUserPasskeyRepository) FindOwner(ctx context.Context, credentialID []byte) (model.PasskeyOwner, error) {
	var owner model.PasskeyOwner
	query := `
		SELECT u.id, u.passkey_user_handle, ` + passkeyColumns + `
		FROM user_passkeys p JOIN users u ON u.id = p.user_id
		WHERE p.credential_id = $1`
	fields := append([]any{&owner.UserID, &owner.UserHandle}, passkeyFields(&owner.Passkey)...)
	err := r.DB.QueryRow(ctx, query, credentialID).Scan(fields...)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.PasskeyOwner{}, ErrPasskeyNotFound
	}
	return owner, err
}

// Create refuse une session émise avant le dernier changement de mot de passe (voir
// requireCurrentSession). Le compte est verrouillé : des ajouts simultanés ne dépassent pas
// limit.
func (r *PgUserPasskeyRepository) Create(ctx context.Context, userID int, passkey model.Passkey, limit int, sessionIssuedAt time.Time) (model.Passkey, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return model.Passkey{}, err
	}
	defer tx.Rollback(ctx)

	if _, err := lockAccount(ctx, tx, userID); err != nil {
		return model.Passkey{}, err
	}
	if err := requireCurrentSession(ctx, tx, userID, sessionIssuedAt); err != nil {
		return model.Passkey{}, err
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM user_passkeys WHERE user_id = $1`, userID).Scan(&count); err != nil {
		return model.Passkey{}, err
	}
	if count >= limit {
		return model.Passkey{}, ErrTooManyPasskeys
	}

	// DO NOTHING plutôt qu'une erreur d'unicité : PostgreSQL journaliserait credential_id.
	query := `
		INSERT INTO user_passkeys (user_id, name, credential_id, public_key, sign_count, transports,
			aaguid, backup_eligible, backup_state)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (credential_id) DO NOTHING
		RETURNING id, created_at`
	c := passkey.Credential
	err = tx.QueryRow(ctx, query, userID, passkey.Name, c.ID, c.PublicKey, int64(c.SignCount), c.Transports,
		c.AAGUID, c.BackupEligible, c.BackupState).Scan(&passkey.ID, &passkey.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Passkey{}, ErrPasskeyTaken
	}
	if err != nil {
		return model.Passkey{}, err
	}
	return passkey, tx.Commit(ctx)
}

// RecordUse enregistre une connexion réussie. Le compteur est comparé au moment de l'écrire :
// de deux connexions simultanées avec la même valeur, une seule passe. Un compteur à 0 des
// deux côtés est celui d'une passkey synchronisée, qui n'en a pas.
func (r *PgUserPasskeyRepository) RecordUse(ctx context.Context, passkeyID int, signCount uint32, backupState bool) error {
	query := `
		UPDATE user_passkeys SET sign_count = $2, backup_state = $3, last_used_at = NOW()
		WHERE id = $1 AND (sign_count < $2 OR (sign_count = 0 AND $2 = 0))`
	cmdTag, err := r.DB.Exec(ctx, query, passkeyID, int64(signCount), backupState)
	if err != nil {
		return err
	}
	if cmdTag.RowsAffected() > 0 {
		return nil
	}
	var exists bool
	if err := r.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM user_passkeys WHERE id = $1)`, passkeyID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrPasskeyCounter
	}
	return ErrPasskeyNotFound
}

func (r *PgUserPasskeyRepository) Rename(ctx context.Context, userID, passkeyID int, name string) error {
	cmdTag, err := r.DB.Exec(ctx, `UPDATE user_passkeys SET name = $1 WHERE id = $2 AND user_id = $3`, name, passkeyID, userID)
	if err != nil {
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrPasskeyNotFound
	}
	return nil
}

// Delete verrouille le compte et vérifie qu'il lui reste un moyen de connexion.
// identitiesUsable indique si une identité externe permet de se connecter : elle ne compte
// pas quand Google est désactivé.
func (r *PgUserPasskeyRepository) Delete(ctx context.Context, userID, passkeyID int, identitiesUsable bool, sessionIssuedAt time.Time) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	hasPassword, err := lockAccount(ctx, tx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPasskeyNotFound
	}
	if err != nil {
		return err
	}
	if err := requireCurrentSession(ctx, tx, userID, sessionIssuedAt); err != nil {
		return err
	}
	cmdTag, err := tx.Exec(ctx, `DELETE FROM user_passkeys WHERE id = $1 AND user_id = $2`, passkeyID, userID)
	if err != nil {
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrPasskeyNotFound
	}
	if !hasPassword {
		if err := requireOtherLoginMethod(ctx, tx, userID, identitiesUsable, true); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// lockAccount verrouille le compte jusqu'à la fin de la transaction et indique s'il a un mot
// de passe. Toute suppression d'un moyen de connexion passe par lui : deux suppressions
// simultanées ne peuvent pas retirer chacune « l'avant-dernier ».
func lockAccount(ctx context.Context, tx pgx.Tx, userID int) (hasPassword bool, err error) {
	err = tx.QueryRow(ctx, `SELECT password_hash IS NOT NULL FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&hasPassword)
	return hasPassword, err
}

// requireOtherLoginMethod s'appelle après la suppression, sous lockAccount, pour un compte
// sans mot de passe. Un moyen de connexion que la configuration désactive ne compte pas.
func requireOtherLoginMethod(ctx context.Context, tx pgx.Tx, userID int, identitiesUsable, passkeysUsable bool) error {
	var remains bool
	query := `
		SELECT ($2 AND EXISTS(SELECT 1 FROM user_identities WHERE user_id = $1))
		    OR ($3 AND EXISTS(SELECT 1 FROM user_passkeys WHERE user_id = $1))`
	if err := tx.QueryRow(ctx, query, userID, identitiesUsable, passkeysUsable).Scan(&remains); err != nil {
		return err
	}
	if !remains {
		return ErrLastLoginMethod
	}
	return nil
}
