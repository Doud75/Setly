package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/auth/oauth"
	"setlist/cache"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
)

const (
	oauthStateTTL  = 10 * time.Minute
	signupTokenTTL = 10 * time.Minute

	oauthModeLogin   = "login"
	oauthModeLink    = "link"
	oauthModeConfirm = "confirm"
)

var (
	ErrInvalidOAuthState    = errors.New("invalid oauth state")
	ErrOAuthAccountMismatch = errors.New("oauth flow started by another account")
	ErrInvalidSignupToken   = errors.New("invalid signup token")
	// ErrOtherGoogleAccount : la confirmation vient d'un compte Google qui n'est pas celui lié.
	ErrOtherGoogleAccount = errors.New("google account is not the linked one")
)

// IdentityService gère les moyens de connexion d'un compte. Google est nil quand
// la fonctionnalité est désactivée : seule ListLoginMethods est alors utilisable.
type IdentityService struct {
	Users      UserService
	Identities repository.UserIdentityRepository
	Google     oauth.Provider
	Redis      *redis.Client
}

type OAuthStartResponse struct {
	AuthorizationURL string `json:"authorization_url"`
	State            string `json:"state"`
}

type OAuthCallbackPayload struct {
	Code  string `json:"code"`
	State string `json:"state"`
}

type StartGoogleConfirmationPayload struct {
	Action ConfirmedAction `json:"action"`
}

type GoogleConfirmationResponse struct {
	Token string `json:"confirmation_token"`
}

type CompleteSignupPayload struct {
	SignupToken string `json:"signup_token"`
	Username    string `json:"username"`
}

type SignupRequiredResponse struct {
	SignupRequired    bool   `json:"signup_required"`
	SignupToken       string `json:"signup_token"`
	SuggestedUsername string `json:"suggested_username"`
}

// pendingSignup est l'identité qui attend le choix d'un nom d'utilisateur.
type pendingSignup struct {
	Subject string `json:"subject"`
	Email   string `json:"email"`
}

type LoginMethodsResponse struct {
	HasPassword bool                 `json:"has_password"`
	Identities  []model.UserIdentity `json:"identities"`
}

// oauthState est ce que le serveur retient entre le départ vers Google et le retour.
type oauthState struct {
	Mode     string          `json:"mode"`
	UserID   int             `json:"user_id,omitempty"`
	Action   ConfirmedAction `json:"action,omitempty"`
	Nonce    string          `json:"nonce"`
	Verifier string          `json:"verifier"`
}

func (s IdentityService) ListLoginMethods(ctx context.Context, userID int) (*LoginMethodsResponse, error) {
	user, err := s.Users.UserRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, mapNotFound(err, ErrUserNotFound)
	}
	identities, err := s.Identities.ListByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &LoginMethodsResponse{HasPassword: user.HasPassword(), Identities: identities}, nil
}

func (s IdentityService) StartGoogleLogin(ctx context.Context) (*OAuthStartResponse, error) {
	return s.startGoogle(ctx, oauthState{Mode: oauthModeLogin})
}

// StartGoogleLink exige le mot de passe du compte, s'il en a un, avant tout départ
// vers Google. Le state obtenu en garde la preuve jusqu'au retour.
func (s IdentityService) StartGoogleLink(ctx context.Context, userID int, payload PasswordConfirmationPayload) (*OAuthStartResponse, error) {
	if _, err := confirmPassword(ctx, s.Users.UserRepo, s.Redis, userID, payload.CurrentPassword); err != nil {
		return nil, err
	}
	return s.startGoogle(ctx, oauthState{Mode: oauthModeLink, UserID: userID})
}

func (s IdentityService) startGoogle(ctx context.Context, state oauthState) (*OAuthStartResponse, error) {
	token := rand.Text()
	state.Nonce = rand.Text()
	state.Verifier = oauth2.GenerateVerifier()

	authorizationURL, err := s.Google.AuthCodeURL(ctx, token, state.Nonce, state.Verifier)
	if err != nil {
		return nil, err
	}
	value, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	if err := cache.Store(ctx, s.Redis, oauthStateKey(token), string(value), oauthStateTTL); err != nil {
		return nil, err
	}
	return &OAuthStartResponse{AuthorizationURL: authorizationURL, State: token}, nil
}

// LoginWithGoogle termine une connexion. Une identité connue reçoit une session ;
// une identité inconnue reçoit de quoi créer un compte (l'un des deux est nil).
func (s IdentityService) LoginWithGoogle(ctx context.Context, payload OAuthCallbackPayload) (*AuthResponse, *SignupRequiredResponse, error) {
	state, err := s.takeState(ctx, payload, oauthModeLogin)
	if err != nil {
		return nil, nil, err
	}
	identity, err := s.Google.Exchange(ctx, payload.Code, state.Nonce, state.Verifier)
	if err != nil {
		return nil, nil, err
	}

	userID, err := s.Identities.FindUserID(ctx, model.ProviderGoogle, identity.Subject)
	if err == nil {
		session, err := s.Users.openSession(ctx, userID, "")
		return session, nil, err
	}
	if !errors.Is(err, repository.ErrIdentityNotFound) {
		return nil, nil, err
	}

	value, err := json.Marshal(pendingSignup{Subject: identity.Subject, Email: identity.Email})
	if err != nil {
		return nil, nil, err
	}
	signupToken := rand.Text()
	if err := cache.Store(ctx, s.Redis, signupTokenKey(signupToken), string(value), signupTokenTTL); err != nil {
		return nil, nil, err
	}
	return nil, &SignupRequiredResponse{
		SignupRequired:    true,
		SignupToken:       signupToken,
		SuggestedUsername: suggestUsername(identity.Name),
	}, nil
}

// CompleteGoogleSignup crée le compte. Le token n'est consommé qu'une fois le
// compte créé, pour que la saisie puisse être corrigée ; en cas de requêtes
// simultanées, c'est l'unicité de l'identité en base qui garantit un seul compte.
func (s IdentityService) CompleteGoogleSignup(ctx context.Context, payload CompleteSignupPayload) (*AuthResponse, error) {
	key := signupTokenKey(payload.SignupToken)
	value, found, err := cache.Peek(ctx, s.Redis, key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrInvalidSignupToken
	}
	var pending pendingSignup
	if err := json.Unmarshal([]byte(value), &pending); err != nil {
		return nil, err
	}

	if err := ValidateUsername(payload.Username); err != nil {
		return nil, err
	}
	user, err := s.Identities.CreateUserWithIdentity(ctx, SanitizeString(payload.Username), googleIdentity(pending.Subject, pending.Email))
	if errors.Is(err, repository.ErrDuplicateUsername) {
		// Deux envois du même formulaire : le nom est pris par le compte que la première
		// requête vient de créer, « nom déjà pris » serait trompeur.
		if _, findErr := s.Identities.FindUserID(ctx, model.ProviderGoogle, pending.Subject); findErr == nil {
			err = repository.ErrIdentityTaken
		}
	}
	if err != nil && !errors.Is(err, repository.ErrIdentityTaken) {
		return nil, err
	}

	if _, _, takeErr := cache.Take(ctx, s.Redis, key); takeErr != nil {
		// Sans conséquence : l'identité est déjà liée, le token ne peut plus rien créer.
		log.Printf("[google] suppression du signup_token: %v", takeErr)
	}
	if err != nil {
		return nil, err
	}
	return s.Users.newSession(ctx, user.ID, "", []model.BandWithRole{})
}

// LinkGoogle termine une liaison. Le compte connecté au retour doit être celui
// qui l'a demandée, avec une session postérieure au dernier changement de mot de passe
// (sinon repository.ErrSessionOutdated).
func (s IdentityService) LinkGoogle(ctx context.Context, userID int, sessionIssuedAt time.Time, payload OAuthCallbackPayload) error {
	state, err := s.takeState(ctx, payload, oauthModeLink)
	if err != nil {
		return err
	}
	if state.UserID != userID {
		return ErrOAuthAccountMismatch
	}
	identity, err := s.Google.Exchange(ctx, payload.Code, state.Nonce, state.Verifier)
	if err != nil {
		return err
	}
	return s.Identities.Link(ctx, userID, googleIdentity(identity.Subject, identity.Email), sessionIssuedAt)
}

// StartGoogleConfirmation prépare la confirmation d'une action sur un compte sans mot de
// passe. Sur un compte qui en a un, elle ne servirait à rien : voir confirmAccount.
func (s IdentityService) StartGoogleConfirmation(ctx context.Context, userID int, payload StartGoogleConfirmationPayload) (*OAuthStartResponse, error) {
	switch payload.Action {
	case ActionSetPassword, ActionAddPasskey, ActionChangeEmail:
		return s.startGoogle(ctx, oauthState{Mode: oauthModeConfirm, UserID: userID, Action: payload.Action})
	default:
		return nil, &ValidationError{Msg: "action inconnue"}
	}
}

// ConfirmWithGoogle vérifie que le titulaire du compte Google lié est présent, et retourne un
// token à usage unique pour l'action demandée au départ.
func (s IdentityService) ConfirmWithGoogle(ctx context.Context, userID int, payload OAuthCallbackPayload) (*GoogleConfirmationResponse, error) {
	state, err := s.takeState(ctx, payload, oauthModeConfirm)
	if err != nil {
		return nil, err
	}
	if state.UserID != userID {
		return nil, ErrOAuthAccountMismatch
	}
	identity, err := s.Google.Exchange(ctx, payload.Code, state.Nonce, state.Verifier)
	if err != nil {
		return nil, err
	}
	owner, err := s.Identities.FindUserID(ctx, model.ProviderGoogle, identity.Subject)
	if errors.Is(err, repository.ErrIdentityNotFound) || (err == nil && owner != userID) {
		return nil, ErrOtherGoogleAccount
	}
	if err != nil {
		return nil, err
	}
	token, err := storeGoogleConfirmation(ctx, s.Redis, googleConfirmation{UserID: userID, Action: state.Action})
	if err != nil {
		return nil, err
	}
	return &GoogleConfirmationResponse{Token: token}, nil
}

// UnlinkGoogle exige le mot de passe du compte. Un compte qui n'en a pas garde Google.
func (s IdentityService) UnlinkGoogle(ctx context.Context, userID int, payload PasswordConfirmationPayload) error {
	if _, err := confirmPassword(ctx, s.Users.UserRepo, s.Redis, userID, payload.CurrentPassword); err != nil {
		return err
	}
	return s.Identities.Unlink(ctx, userID, model.ProviderGoogle)
}

func googleIdentity(subject, email string) model.ExternalIdentity {
	return model.ExternalIdentity{Provider: model.ProviderGoogle, ProviderUserID: subject, Email: email}
}

// takeState consomme l'état dès sa première présentation, même si la suite échoue.
func (s IdentityService) takeState(ctx context.Context, payload OAuthCallbackPayload, mode string) (oauthState, error) {
	value, found, err := cache.Take(ctx, s.Redis, oauthStateKey(payload.State))
	if err != nil {
		return oauthState{}, err
	}
	if !found || payload.Code == "" {
		return oauthState{}, ErrInvalidOAuthState
	}
	var state oauthState
	if err := json.Unmarshal([]byte(value), &state); err != nil {
		return oauthState{}, err
	}
	if state.Mode != mode {
		return oauthState{}, ErrInvalidOAuthState
	}
	return state, nil
}

func oauthStateKey(state string) string {
	return "oauth:state:" + sha256Hex(state)
}

func signupTokenKey(token string) string {
	return "oauth:signup:" + sha256Hex(token)
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

var latinToASCII = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "æ", "ae",
	"ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ñ", "n",
	"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "œ", "oe",
	"ù", "u", "ú", "u", "û", "u", "ü", "u", "ý", "y", "ÿ", "y", "ß", "ss",
	"À", "A", "Á", "A", "Â", "A", "Ã", "A", "Ä", "A", "Å", "A", "Æ", "AE",
	"Ç", "C", "È", "E", "É", "E", "Ê", "E", "Ë", "E",
	"Ì", "I", "Í", "I", "Î", "I", "Ï", "I", "Ñ", "N",
	"Ò", "O", "Ó", "O", "Ô", "O", "Õ", "O", "Ö", "O", "Ø", "O", "Œ", "OE",
	"Ù", "U", "Ú", "U", "Û", "U", "Ü", "U", "Ý", "Y", "Ÿ", "Y",
)

// suggestUsername dérive du nom Google un nom que ValidateUsername accepte.
func suggestUsername(name string) string {
	const fallback = "musicien"

	words := strings.FieldsFunc(latinToASCII.Replace(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
	username := strings.Join(words, "_")
	if len(username) > 50 {
		username = strings.TrimRight(username[:50], "_")
	}
	if len(username) < 3 {
		return fallback
	}
	return username
}
