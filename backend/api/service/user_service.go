package service

import (
	"context"
	"errors"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/auth"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
)

var (
	ErrInvalidCredentials      = errors.New("invalid credentials")
	ErrUserNotFound            = errors.New("user not found")
	ErrWrongCurrentPassword    = errors.New("invalid current password")
	ErrAlreadyBandMember       = errors.New("user is already a member of this band")
	ErrUserPasswordRequired    = errors.New("user not found, and password is required to create a new one")
	ErrNotBandMember           = errors.New("you are not a member of this band")
	ErrLastAdmin               = errors.New("cannot leave: user is the last admin of the band")
	ErrBandNameRequired        = errors.New("band name cannot be empty")
	ErrBandNotFoundOrNotMember = errors.New("band not found or user is not a member")
	ErrInvalidRole             = errors.New("invalid role")
	ErrCannotDemoteLastAdmin   = errors.New("cannot demote the last admin of the band")
)

type UserService struct {
	UserRepo             repository.UserRepository
	RefreshTokenRepo     repository.RefreshTokenRepository
	MemberInvitationRepo repository.MemberInvitationRepository
	JWTSecret            string
	// Email est nil quand l'envoi d'emails n'est pas configuré.
	Email *EmailService
	// Redis compte les essais du mot de passe actuel. Voir confirmPassword.
	Redis *redis.Client
}

type AuthPayload struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// Email est facultatif, et ignoré si l'envoi d'emails n'est pas configuré.
	Email    string `json:"email"`
	ClientIP string `json:"-"`
}

type LoginPayload struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type UpdatePasswordPayload struct {
	CurrentPassword string `json:"current_password"`
	// GoogleConfirmation remplace CurrentPassword pour définir un premier mot de passe.
	GoogleConfirmation string `json:"google_confirmation"`
	NewPassword        string `json:"new_password"`
	// RefreshToken est celui de l'appareil qui fait la demande. Sans lui, le mot de passe
	// change et toutes les sessions sont fermées, celle de l'appareil comprise.
	RefreshToken string `json:"refresh_token"`
}

type InviteMemberPayload struct {
	Username string  `json:"username"`
	Password *string `json:"password"`
}

const (
	MemberAdded   = "added"
	MemberInvited = "invited"
)

// InviteMemberResult distingue un compte créé et ajouté (MemberAdded, avec User) d'un
// compte existant, qui doit d'abord accepter (MemberInvited, User vide).
type InviteMemberResult struct {
	Status   string
	Username string
	User     model.User
}

type AuthResponse struct {
	Token         string               `json:"token"`
	RefreshToken  string               `json:"refresh_token"`
	Bands         []model.BandWithRole `json:"bands"`
	DefaultBandID *int                 `json:"default_band_id"`
}

func (s UserService) Signup(ctx context.Context, payload AuthPayload) (*AuthResponse, error) {
	if err := ValidateUsername(payload.Username); err != nil {
		return nil, err
	}
	if err := ValidatePassword(payload.Password); err != nil {
		return nil, err
	}

	email := ""
	if s.Email != nil {
		email = SanitizeString(payload.Email)
	}
	if email != "" {
		if err := ValidateEmail(email); err != nil {
			return nil, err
		}
	}

	payload.Username = SanitizeString(payload.Username)

	hashedPassword, err := auth.HashPassword(payload.Password)
	if err != nil {
		return nil, err
	}

	user, err := s.UserRepo.CreateUser(ctx, payload.Username, hashedPassword)
	if err != nil {
		return nil, err
	}

	session, err := s.newSession(ctx, user.ID, "", []model.BandWithRole{})
	if err != nil {
		return nil, err
	}
	if email != "" {
		s.Email.requestAtSignup(ctx, EmailRequester{UserID: user.ID, SessionIssuedAt: time.Now(), IP: payload.ClientIP}, user.Username, email)
	}
	return session, nil
}

func (s UserService) Login(ctx context.Context, payload LoginPayload) (*AuthResponse, error) {
	user, err := s.UserRepo.FindUserByUsername(ctx, payload.Username)
	if err != nil {
		return nil, mapNotFound(err, ErrInvalidCredentials)
	}

	if !auth.CheckPasswordHash(payload.Password, user.PasswordHash) {
		return nil, ErrInvalidCredentials
	}

	session, err := s.openSession(ctx, user.ID, user.PasswordHash)
	if errors.Is(err, repository.ErrPasswordChanged) {
		return nil, ErrInvalidCredentials
	}
	return session, err
}

// openSession ouvre la session d'un compte existant, avec ses groupes. Voir newSession
// pour verifiedHash.
func (s UserService) openSession(ctx context.Context, userID int, verifiedHash string) (*AuthResponse, error) {
	bands, err := s.UserRepo.FindBandsWithRoleByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return s.newSession(ctx, userID, verifiedHash, bands)
}

// newSession construit la session, quel que soit le moyen de connexion. verifiedHash est
// le hash du mot de passe vérifié, vide sans mot de passe : s'il a changé entre-temps,
// aucune session n'est ouverte (repository.ErrPasswordChanged).
func (s UserService) newSession(ctx context.Context, userID int, verifiedHash string, bands []model.BandWithRole) (*AuthResponse, error) {
	// Émis avant l'enregistrement de la session : si le mot de passe change juste après
	// lui, ce JWT doit rester antérieur au changement.
	token, err := auth.GenerateJWT(s.JWTSecret, userID)
	if err != nil {
		return nil, err
	}

	refreshToken, tokenHash, err := newRefreshToken()
	if err != nil {
		return nil, err
	}

	expiresAt := time.Now().Add(auth.RefreshTokenDuration)
	if verifiedHash == "" {
		err = s.RefreshTokenRepo.CreateUserSession(ctx, userID, tokenHash, expiresAt)
	} else {
		err = s.RefreshTokenRepo.CreatePasswordSession(ctx, userID, verifiedHash, tokenHash, expiresAt)
	}
	if err != nil {
		return nil, err
	}

	return newAuthResponse(token, refreshToken, bands), nil
}

func newRefreshToken() (token string, hash string, err error) {
	if token, err = auth.GenerateRefreshToken(); err != nil {
		return "", "", err
	}
	hash, err = auth.HashRefreshToken(token)
	return token, hash, err
}

func newAuthResponse(token, refreshToken string, bands []model.BandWithRole) *AuthResponse {
	var defaultBandID *int
	for _, b := range bands {
		if b.IsDefault {
			id := b.ID
			defaultBandID = &id
			break
		}
	}
	return &AuthResponse{
		Token:         token,
		RefreshToken:  refreshToken,
		Bands:         bands,
		DefaultBandID: defaultBandID,
	}
}

// UpdatePassword change le mot de passe, ou en définit un premier sur un compte
// qui n'en a pas, après une confirmation par Google. Toutes les
// sessions du compte sont fermées. Retourne la nouvelle session de l'appareil, ou nil
// s'il n'a pas présenté de refresh token valide.
func (s UserService) UpdatePassword(ctx context.Context, userID int, payload UpdatePasswordPayload) (*AuthResponse, error) {
	user, err := confirmPassword(ctx, s.UserRepo, s.Redis, userID, payload.CurrentPassword)
	if err != nil {
		return nil, err
	}

	if err := ValidatePassword(payload.NewPassword); err != nil {
		return nil, err
	}
	// Après la validation : un nouveau mot de passe refusé ne consomme pas la confirmation.
	if err := consumeGoogleConfirmation(ctx, s.Redis, user, ActionSetPassword, payload.GoogleConfirmation); err != nil {
		return nil, err
	}

	newHashedPassword, err := auth.HashPassword(payload.NewPassword)
	if err != nil {
		return nil, err
	}

	change := model.PasswordChange{UserID: userID, CurrentHash: user.PasswordHash, NewHash: newHashedPassword}
	var refreshToken string
	var bands []model.BandWithRole
	if payload.RefreshToken != "" {
		if change.PresentedTokenHash, err = auth.HashRefreshToken(payload.RefreshToken); err != nil {
			return nil, err
		}
		if refreshToken, change.SessionTokenHash, err = newRefreshToken(); err != nil {
			return nil, err
		}
		change.SessionExpiresAt = time.Now().Add(auth.RefreshTokenDuration)
		// Lu avant le changement : un échec ici ne doit rien modifier.
		if bands, err = s.UserRepo.FindBandsWithRoleByUserID(ctx, userID); err != nil {
			return nil, err
		}
	}

	sessionOpened, err := s.UserRepo.ChangePassword(ctx, change)
	if errors.Is(err, repository.ErrPasswordChanged) {
		return nil, ErrWrongCurrentPassword
	}
	if err != nil || !sessionOpened {
		return nil, err
	}

	// Émis après le changement, contrairement à newSession : il doit lui être postérieur.
	token, err := auth.GenerateJWT(s.JWTSecret, userID)
	if err != nil {
		return nil, err
	}
	return newAuthResponse(token, refreshToken, bands), nil
}

func (s UserService) GetBandMembers(ctx context.Context, bandID int) ([]model.BandMember, error) {
	return s.UserRepo.GetMembersByBandID(ctx, bandID)
}

// InviteMember crée et ajoute un compte inconnu, mais n'ajoute jamais un compte
// existant sans son accord : il reçoit une invitation en attente.
func (s UserService) InviteMember(ctx context.Context, bandID, inviterID int, payload InviteMemberPayload) (InviteMemberResult, error) {
	if payload.Username == "" {
		return InviteMemberResult{}, &ValidationError{Msg: "le nom d'utilisateur est requis"}
	}
	if err := ValidateUsername(payload.Username); err != nil {
		return InviteMemberResult{}, err
	}
	payload.Username = SanitizeString(payload.Username)

	existingUser, err := s.UserRepo.FindUserByUsername(ctx, payload.Username)
	if err == nil {
		isMember, err := s.UserRepo.IsUserInBand(ctx, existingUser.ID, bandID)
		if err != nil {
			return InviteMemberResult{}, err
		}
		if isMember {
			return InviteMemberResult{}, ErrAlreadyBandMember
		}

		err = s.MemberInvitationRepo.Create(ctx, bandID, existingUser.ID, inviterID)
		if errors.Is(err, repository.ErrAlreadyMember) {
			return InviteMemberResult{}, ErrAlreadyBandMember
		}
		if err != nil {
			return InviteMemberResult{}, err
		}
		return InviteMemberResult{Status: MemberInvited, Username: existingUser.Username}, nil
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		return InviteMemberResult{}, err
	}

	if payload.Password == nil || *payload.Password == "" {
		return InviteMemberResult{}, ErrUserPasswordRequired
	}
	if err := ValidatePassword(*payload.Password); err != nil {
		return InviteMemberResult{}, err
	}

	hashedPassword, err := auth.HashPassword(*payload.Password)
	if err != nil {
		return InviteMemberResult{}, err
	}

	newUser, err := s.UserRepo.CreateUserAndAddToBand(ctx, bandID, payload.Username, hashedPassword, "member")
	if err != nil {
		return InviteMemberResult{}, err
	}

	return InviteMemberResult{Status: MemberAdded, Username: newUser.Username, User: newUser}, nil
}

func (s UserService) RemoveMember(ctx context.Context, bandID int, userID int) error {
	return s.UserRepo.RemoveUserFromBand(ctx, bandID, userID)
}

// ChangeMemberRole promeut/rétrograde un membre du groupe. Refuse un rôle inconnu et
// empêche de rétrograder le dernier administrateur (sinon le groupe n'aurait plus d'admin).
func (s UserService) ChangeMemberRole(ctx context.Context, bandID int, targetUserID int, newRole string) error {
	if newRole != "admin" && newRole != "member" {
		return ErrInvalidRole
	}

	currentRole, err := s.UserRepo.GetUserRoleInBand(ctx, targetUserID, bandID)
	if err != nil {
		return mapNotFound(err, ErrNotBandMember)
	}

	if currentRole == newRole {
		return nil
	}

	if currentRole == "admin" && newRole == "member" {
		count, err := s.UserRepo.GetAdminCountInBand(ctx, bandID)
		if err != nil {
			return err
		}
		if count <= 1 {
			return ErrCannotDemoteLastAdmin
		}
	}

	return s.UserRepo.UpdateUserRoleInBand(ctx, targetUserID, bandID, newRole)
}

func (s UserService) LeaveBand(ctx context.Context, userID int, bandID int) error {
	role, err := s.UserRepo.GetUserRoleInBand(ctx, userID, bandID)
	if err != nil {
		return mapNotFound(err, ErrNotBandMember)
	}

	if role == "admin" {
		count, err := s.UserRepo.GetAdminCountInBand(ctx, bandID)
		if err != nil {
			return err
		}
		if count <= 1 {
			return ErrLastAdmin
		}
	}

	allBands, err := s.UserRepo.FindBandsWithRoleByUserID(ctx, userID)
	if err != nil {
		return err
	}
	var wasDefault bool
	for _, b := range allBands {
		if b.ID == bandID && b.IsDefault {
			wasDefault = true
			break
		}
	}

	if err := s.UserRepo.RemoveUserFromBand(ctx, bandID, userID); err != nil {
		return err
	}

	if wasDefault {
		for _, b := range allBands {
			if b.ID != bandID {
				_ = s.UserRepo.SetDefaultBand(ctx, userID, b.ID)
				break
			}
		}
	}

	return nil
}

func (s UserService) CreateBand(ctx context.Context, name string, ownerUserID int) (model.Band, error) {
	if err := validateRequired("Le nom du groupe", name, maxBandNameLength, ErrBandNameRequired); err != nil {
		return model.Band{}, err
	}
	band, err := s.UserRepo.CreateBand(ctx, name, ownerUserID)
	if err != nil {
		return model.Band{}, err
	}

	bands, err := s.UserRepo.FindBandsWithRoleByUserID(ctx, ownerUserID)
	if err == nil && len(bands) == 1 {
		_ = s.UserRepo.SetDefaultBand(ctx, ownerUserID, band.ID)
	}

	return band, nil
}

func (s UserService) GetUserBands(ctx context.Context, userID int) ([]model.BandWithRole, error) {
	return s.UserRepo.FindBandsWithRoleByUserID(ctx, userID)
}

func (s UserService) SetDefaultBand(ctx context.Context, userID int, bandID int) error {
	isMember, err := s.UserRepo.IsUserInBand(ctx, userID, bandID)
	if err != nil {
		return err
	}
	if !isMember {
		return ErrBandNotFoundOrNotMember
	}
	return s.UserRepo.SetDefaultBand(ctx, userID, bandID)
}
