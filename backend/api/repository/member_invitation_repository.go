package repository

import (
	"context"
	"errors"
	"setlist/api/model"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrAlreadyMember = errors.New("user is already a member of the band")

// MemberInvitationRepository gère les invitations en attente de comptes existants.
// Accept, Decline et Cancel retournent ErrInvitationNotFound si l'invitation
// n'existe pas ou n'appartient pas au compte ou au groupe donné.
type MemberInvitationRepository interface {
	Create(ctx context.Context, bandID, userID, invitedBy int) error
	ListByUserID(ctx context.Context, userID int) ([]model.ReceivedInvitation, error)
	ListByBandID(ctx context.Context, bandID int) ([]model.PendingInvitation, error)
	Accept(ctx context.Context, invitationID, userID int) (model.Band, error)
	Decline(ctx context.Context, invitationID, userID int) error
	Cancel(ctx context.Context, invitationID, bandID int) error
}

type PgMemberInvitationRepository struct {
	DB *pgxpool.Pool
}

// lockUser sérialise les changements d'appartenance d'un compte. Sans ce verrou, une
// invitation créée pendant que la personne rejoint le groupe resterait en attente.
// NO KEY UPDATE laisse passer les clés étrangères : deux admins qui s'invitent
// mutuellement ne se bloquent pas.
func lockUser(ctx context.Context, tx pgx.Tx, userID int) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID)
	return err
}

// insertMember ajoute le compte au groupe et indique si la ligne a été créée : un membre
// garde son rôle. Le premier groupe du compte devient son groupe par défaut. À appeler
// après lockUser, sinon deux premiers groupes simultanés seraient tous deux par défaut.
func insertMember(ctx context.Context, tx pgx.Tx, userID, bandID int, role string) (bool, error) {
	query := `
		INSERT INTO band_users (user_id, band_id, role, is_default)
		VALUES ($1, $2, $3, NOT EXISTS (SELECT 1 FROM band_users WHERE user_id = $1))
		ON CONFLICT (user_id, band_id) DO NOTHING
	`
	cmdTag, err := tx.Exec(ctx, query, userID, bandID, role)
	if err != nil {
		return false, err
	}
	return cmdTag.RowsAffected() == 1, nil
}

// Create réussit sans rien changer si l'invitation est déjà en attente, et retourne
// ErrAlreadyMember si la personne fait déjà partie du groupe.
func (r *PgMemberInvitationRepository) Create(ctx context.Context, bandID, userID, invitedBy int) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := lockUser(ctx, tx, userID); err != nil {
		return err
	}

	var isMember bool
	memberQuery := `SELECT EXISTS(SELECT 1 FROM band_users WHERE user_id = $1 AND band_id = $2)`
	if err := tx.QueryRow(ctx, memberQuery, userID, bandID).Scan(&isMember); err != nil {
		return err
	}
	if isMember {
		return ErrAlreadyMember
	}

	insertQuery := `
		INSERT INTO band_member_invitations (band_id, user_id, invited_by)
		VALUES ($1, $2, $3)
		ON CONFLICT (band_id, user_id) DO NOTHING
	`
	if _, err := tx.Exec(ctx, insertQuery, bandID, userID, invitedBy); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PgMemberInvitationRepository) ListByUserID(ctx context.Context, userID int) ([]model.ReceivedInvitation, error) {
	query := `
		SELECT i.id, b.name, u.username
		FROM band_member_invitations i
		JOIN bands b ON b.id = i.band_id
		LEFT JOIN users u ON u.id = i.invited_by
		WHERE i.user_id = $1
		ORDER BY i.created_at DESC, i.id DESC
	`
	rows, err := r.DB.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	invitations := make([]model.ReceivedInvitation, 0)
	for rows.Next() {
		var inv model.ReceivedInvitation
		if err := rows.Scan(&inv.ID, &inv.BandName, &inv.InvitedBy); err != nil {
			return nil, err
		}
		invitations = append(invitations, inv)
	}
	return invitations, rows.Err()
}

func (r *PgMemberInvitationRepository) ListByBandID(ctx context.Context, bandID int) ([]model.PendingInvitation, error) {
	query := `
		SELECT i.id, u.username, i.created_at
		FROM band_member_invitations i
		JOIN users u ON u.id = i.user_id
		WHERE i.band_id = $1
		ORDER BY i.created_at DESC, i.id DESC
	`
	rows, err := r.DB.Query(ctx, query, bandID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	invitations := make([]model.PendingInvitation, 0)
	for rows.Next() {
		var inv model.PendingInvitation
		if err := rows.Scan(&inv.ID, &inv.Username, &inv.CreatedAt); err != nil {
			return nil, err
		}
		invitations = append(invitations, inv)
	}
	return invitations, rows.Err()
}

// Accept consomme l'invitation et crée l'appartenance dans la même transaction. Si
// l'admin annule en même temps, un seul des deux DELETE trouve la ligne.
func (r *PgMemberInvitationRepository) Accept(ctx context.Context, invitationID, userID int) (model.Band, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return model.Band{}, err
	}
	defer tx.Rollback(ctx)

	if err := lockUser(ctx, tx, userID); err != nil {
		return model.Band{}, err
	}

	var band model.Band
	deleteQuery := `
		DELETE FROM band_member_invitations i
		USING bands b
		WHERE i.id = $1 AND i.user_id = $2 AND b.id = i.band_id
		RETURNING b.id, b.name
	`
	err = tx.QueryRow(ctx, deleteQuery, invitationID, userID).Scan(&band.ID, &band.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Band{}, ErrInvitationNotFound
	}
	if err != nil {
		return model.Band{}, err
	}

	if _, err := insertMember(ctx, tx, userID, band.ID, "member"); err != nil {
		return model.Band{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Band{}, err
	}
	return band, nil
}

func (r *PgMemberInvitationRepository) Decline(ctx context.Context, invitationID, userID int) error {
	return r.deleteOne(ctx, `DELETE FROM band_member_invitations WHERE id = $1 AND user_id = $2`, invitationID, userID)
}

func (r *PgMemberInvitationRepository) Cancel(ctx context.Context, invitationID, bandID int) error {
	return r.deleteOne(ctx, `DELETE FROM band_member_invitations WHERE id = $1 AND band_id = $2`, invitationID, bandID)
}

func (r *PgMemberInvitationRepository) deleteOne(ctx context.Context, query string, args ...any) error {
	cmdTag, err := r.DB.Exec(ctx, query, args...)
	if err != nil {
		return err
	}
	if cmdTag.RowsAffected() == 0 {
		return ErrInvitationNotFound
	}
	return nil
}
