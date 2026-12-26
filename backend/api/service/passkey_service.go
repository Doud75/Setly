package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/cache"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/redis/go-redis/v9"
)

const (
	passkeyChallengeTTL  = 5 * time.Minute
	maxPasskeys          = 10
	passkeyMaxNameLength = 100
	defaultPasskeyName   = "Passkey"
	userHandleLength     = 64 // le maximum, recommandé par la spécification WebAuthn

	passkeyModeLogin    = "login"
	passkeyModeRegister = "register"
)

var (
	// ErrInvalidPasskeyChallenge : ajout inconnu, expiré, déjà terminé ou demandé par un autre
	// compte.
	ErrInvalidPasskeyChallenge = errors.New("invalid passkey challenge")
	// ErrPasskeyRefused : la réponse de l'appareil n'est pas valable.
	ErrPasskeyRefused = errors.New("passkey response refused")
	// ErrPasskeyLoginFailed couvre toutes les connexions refusées, sans dire pourquoi.
	ErrPasskeyLoginFailed = errors.New("passkey login failed")
)

// PasskeyService gère les passkeys. Il n'existe que si elles sont configurées.
type PasskeyService struct {
	Users        UserService
	Passkeys     repository.UserPasskeyRepository
	RelyingParty *webauthn.WebAuthn
	Redis        *redis.Client
	// GoogleEnabled : un compte Google lié peut rester le dernier moyen de connexion.
	GoogleEnabled bool
}

type BeginPasskeyPayload struct {
	Name string `json:"name"`
	AccountConfirmationPayload
}

// PasskeyRequest est ce que l'appareil doit signer. Token retrouve le challenge : le
// serveur SvelteKit le garde dans un cookie `HttpOnly`.
type PasskeyRequest struct {
	Token   string `json:"token"`
	Options any    `json:"options"`
}

// PasskeyResponsePayload porte la réponse de l'appareil, telle quelle.
type PasskeyResponsePayload struct {
	Token      string          `json:"token"`
	Credential json.RawMessage `json:"credential"`
}

type RenamePasskeyPayload struct {
	Name string `json:"name"`
}

// passkeyChallenge est ce que le serveur retient entre la demande et la réponse.
type passkeyChallenge struct {
	Mode    string               `json:"mode"`
	UserID  int                  `json:"user_id,omitempty"`
	Name    string               `json:"name,omitempty"`
	Session webauthn.SessionData `json:"session"`
}

// passkeyUser présente un compte à la bibliothèque.
type passkeyUser struct {
	handle   []byte
	name     string
	passkeys []model.Passkey
}

func (u passkeyUser) WebAuthnID() []byte          { return u.handle }
func (u passkeyUser) WebAuthnName() string        { return u.name }
func (u passkeyUser) WebAuthnDisplayName() string { return u.name }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential {
	credentials := make([]webauthn.Credential, len(u.passkeys))
	for i, passkey := range u.passkeys {
		c := passkey.Credential
		credentials[i] = webauthn.Credential{
			ID:        c.ID,
			PublicKey: c.PublicKey,
			Flags: webauthn.CredentialFlags{
				UserPresent: true, UserVerified: true, // exigés à l'ajout
				BackupEligible: c.BackupEligible, BackupState: c.BackupState,
			},
			Authenticator: webauthn.Authenticator{AAGUID: c.AAGUID, SignCount: c.SignCount},
		}
		for _, transport := range c.Transports {
			credentials[i].Transport = append(credentials[i].Transport, protocol.AuthenticatorTransport(transport))
		}
	}
	return credentials
}

// NewRelyingParty vérifie la configuration. La bibliothèque accepterait des origines qui ne
// correspondent pas au domaine : toutes les connexions échoueraient alors sans explication.
func NewRelyingParty(rpID, origins, name string) (*webauthn.WebAuthn, error) {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	if err := protocol.ValidateRPID(rpID); err != nil {
		return nil, errors.New("WEBAUTHN_RP_ID n'est pas un nom de domaine")
	}
	var allowed []string
	for origin := range strings.SplitSeq(origins, ",") {
		parsed, err := parseOrigin(strings.TrimSpace(origin), rpID)
		if err != nil {
			return nil, err
		}
		allowed = append(allowed, parsed)
	}
	limit := webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyChallengeTTL}
	return webauthn.New(&webauthn.Config{
		RPID:          rpID,
		RPDisplayName: strings.TrimSpace(name),
		RPOrigins:     allowed,
		// L'origine de l'appareil n'est pas vérifiée : inutile de la lui demander.
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			RequireResidentKey: protocol.ResidentKeyRequired(),
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			UserVerification:   protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{Login: limit, Registration: limit},
		// Aucune extension n'est demandée ni utilisée. Certains gestionnaires de mots de passe
		// en renvoient quand même : les refuser empêcherait leurs utilisateurs de se connecter.
		ExtensionsUnsolicitedOutputPolicy: protocol.UnsolicitedOutputPolicyIgnore,
	})
}

// parseOrigin exige l'adresse d'un site du domaine rpID, en HTTPS sauf sur localhost.
func parseOrigin(raw, rpID string) (string, error) {
	site, err := ParsePublicURL(raw)
	if err != nil {
		return "", errors.New("WEBAUTHN_RP_ORIGINS contient une valeur qui n'est pas l'adresse d'un site")
	}
	parsed, err := url.Parse(strings.ToLower(site))
	if err != nil {
		return "", errors.New("WEBAUTHN_RP_ORIGINS contient une valeur qui n'est pas l'adresse d'un site")
	}
	host := parsed.Hostname()
	if host != rpID && !strings.HasSuffix(host, "."+rpID) {
		return "", errors.New("WEBAUTHN_RP_ORIGINS contient une adresse hors du domaine WEBAUTHN_RP_ID")
	}
	if parsed.Scheme != "https" && host != "localhost" && !strings.HasSuffix(host, ".localhost") {
		return "", errors.New("WEBAUTHN_RP_ORIGINS doit utiliser https, sauf sur localhost")
	}
	return parsed.String(), nil
}

func (s *PasskeyService) List(ctx context.Context, userID int) ([]model.Passkey, error) {
	return s.Passkeys.ListByUserID(ctx, userID)
}

// BeginRegistration exige le mot de passe du compte, ou une confirmation par Google, avant de
// créer le challenge. Le nom est vérifié ici aussi : le refuser après coup laisserait sur l'appareil
// une passkey inutilisable.
func (s *PasskeyService) BeginRegistration(ctx context.Context, userID int, payload BeginPasskeyPayload) (*PasskeyRequest, error) {
	if SanitizeString(payload.Name) == "" {
		payload.Name = defaultPasskeyName
	}
	name, err := passkeyName(payload.Name)
	if err != nil {
		return nil, err
	}
	account, err := confirmAccount(ctx, s.Users.UserRepo, s.Redis, userID, ActionAddPasskey, payload.AccountConfirmationPayload)
	if err != nil {
		return nil, err
	}
	user, err := s.user(ctx, account)
	if err != nil {
		return nil, err
	}
	if len(user.passkeys) >= maxPasskeys {
		return nil, repository.ErrTooManyPasskeys
	}

	// L'appareil refuse alors de créer une seconde passkey pour ce compte.
	known := webauthn.Credentials(user.WebAuthnCredentials()).CredentialDescriptors()
	creation, session, err := s.RelyingParty.BeginRegistration(user, webauthn.WithExclusions(known))
	if err != nil {
		return nil, err
	}
	challenge := passkeyChallenge{Mode: passkeyModeRegister, UserID: userID, Name: name, Session: *session}
	return s.storeChallenge(ctx, challenge, creation.Response)
}

// FinishRegistration enregistre la passkey. La session doit être postérieure au dernier
// changement de mot de passe (sinon repository.ErrSessionOutdated).
func (s *PasskeyService) FinishRegistration(ctx context.Context, userID int, sessionIssuedAt time.Time, payload PasskeyResponsePayload) (model.Passkey, error) {
	challenge, err := s.takeChallenge(ctx, payload.Token, passkeyModeRegister)
	if err != nil {
		return model.Passkey{}, err
	}
	if challenge.UserID != userID {
		return model.Passkey{}, ErrInvalidPasskeyChallenge
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(payload.Credential)
	if err != nil {
		logPasskeyRefusal("ajout", err)
		return model.Passkey{}, ErrPasskeyRefused
	}
	user := passkeyUser{handle: challenge.Session.UserID}
	credential, err := s.RelyingParty.CreateCredential(user, challenge.Session, parsed)
	if err != nil {
		logPasskeyRefusal("ajout", err)
		return model.Passkey{}, ErrPasskeyRefused
	}

	passkey, err := s.Passkeys.Create(ctx, userID, model.Passkey{
		Name: challenge.Name,
		Credential: model.PasskeyCredential{
			ID:             credential.ID,
			PublicKey:      credential.PublicKey,
			SignCount:      credential.Authenticator.SignCount,
			Transports:     knownTransports(credential.Transport),
			AAGUID:         credential.Authenticator.AAGUID,
			BackupEligible: credential.Flags.BackupEligible,
			BackupState:    credential.Flags.BackupState,
		},
	}, maxPasskeys, sessionIssuedAt)
	return passkey, mapNotFound(err, ErrUserNotFound)
}

// BeginLogin ne demande aucun nom d'utilisateur : l'appareil propose ses passkeys.
func (s *PasskeyService) BeginLogin(ctx context.Context) (*PasskeyRequest, error) {
	assertion, session, err := s.RelyingParty.BeginDiscoverableLogin()
	if err != nil {
		return nil, err
	}
	return s.storeChallenge(ctx, passkeyChallenge{Mode: passkeyModeLogin, Session: *session}, assertion.Response)
}

// FinishLogin ouvre la même session que UserService.Login. Tout refus donne
// ErrPasskeyLoginFailed ; seules les pannes gardent leur erreur.
func (s *PasskeyService) FinishLogin(ctx context.Context, payload PasskeyResponsePayload) (*AuthResponse, error) {
	challenge, err := s.takeChallenge(ctx, payload.Token, passkeyModeLogin)
	if errors.Is(err, ErrInvalidPasskeyChallenge) {
		return nil, ErrPasskeyLoginFailed
	}
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(payload.Credential)
	if err != nil {
		logPasskeyRefusal("connexion", err)
		return nil, ErrPasskeyLoginFailed
	}

	var owner model.PasskeyOwner
	var lookupErr error
	// La bibliothèque compare ensuite l'identifiant reçu à celui du compte propriétaire.
	findOwner := func(credentialID, _ []byte) (webauthn.User, error) {
		if owner, lookupErr = s.Passkeys.FindOwner(ctx, credentialID); lookupErr != nil {
			return nil, lookupErr
		}
		return passkeyUser{handle: owner.UserHandle, passkeys: []model.Passkey{owner.Passkey}}, nil
	}
	_, credential, err := s.RelyingParty.ValidatePasskeyLogin(findOwner, challenge.Session, parsed)
	if lookupErr != nil && !errors.Is(lookupErr, repository.ErrPasskeyNotFound) {
		return nil, lookupErr
	}
	if err != nil {
		logPasskeyRefusal("connexion", err)
		return nil, ErrPasskeyLoginFailed
	}

	// La bibliothèque signale un compteur qui recule sans refuser la connexion.
	err = repository.ErrPasskeyCounter
	if !credential.Authenticator.CloneWarning {
		err = s.Passkeys.RecordUse(ctx, owner.Passkey.ID, credential.Authenticator.SignCount, credential.Flags.BackupState)
	}
	switch {
	case errors.Is(err, repository.ErrPasskeyCounter):
		log.Printf("[Warning][passkey] compte %d, passkey %d: connexion refusée, son compteur recule (copie possible)", owner.UserID, owner.Passkey.ID)
		return nil, ErrPasskeyLoginFailed
	case errors.Is(err, repository.ErrPasskeyNotFound): // supprimée entre-temps
		return nil, ErrPasskeyLoginFailed
	case err != nil:
		return nil, err
	}
	return s.Users.openSession(ctx, owner.UserID, "")
}

func (s *PasskeyService) Rename(ctx context.Context, userID, passkeyID int, payload RenamePasskeyPayload) error {
	name, err := passkeyName(payload.Name)
	if err != nil {
		return err
	}
	return s.Passkeys.Rename(ctx, userID, passkeyID, name)
}

// Delete exige le mot de passe du compte, s'il en a un.
func (s *PasskeyService) Delete(ctx context.Context, userID, passkeyID int, sessionIssuedAt time.Time, payload PasswordConfirmationPayload) error {
	if _, err := confirmPassword(ctx, s.Users.UserRepo, s.Redis, userID, payload.CurrentPassword); err != nil {
		return err
	}
	return s.Passkeys.Delete(ctx, userID, passkeyID, s.GoogleEnabled, sessionIssuedAt)
}

func (s *PasskeyService) user(ctx context.Context, account model.User) (passkeyUser, error) {
	candidate := make([]byte, userHandleLength)
	rand.Read(candidate) // n'échoue jamais
	handle, err := s.Passkeys.EnsureUserHandle(ctx, account.ID, candidate)
	if err != nil {
		return passkeyUser{}, mapNotFound(err, ErrUserNotFound)
	}
	passkeys, err := s.Passkeys.ListByUserID(ctx, account.ID)
	return passkeyUser{handle: handle, name: account.Username, passkeys: passkeys}, err
}

func (s *PasskeyService) storeChallenge(ctx context.Context, challenge passkeyChallenge, options any) (*PasskeyRequest, error) {
	value, err := json.Marshal(challenge)
	if err != nil {
		return nil, err
	}
	token := rand.Text()
	if err := cache.Store(ctx, s.Redis, passkeyChallengeKey(token), string(value), passkeyChallengeTTL); err != nil {
		return nil, err
	}
	return &PasskeyRequest{Token: token, Options: options}, nil
}

// takeChallenge consomme le challenge dès sa première présentation, même si la suite échoue.
func (s *PasskeyService) takeChallenge(ctx context.Context, token, mode string) (passkeyChallenge, error) {
	value, found, err := cache.Take(ctx, s.Redis, passkeyChallengeKey(token))
	if err != nil {
		return passkeyChallenge{}, err
	}
	if !found {
		return passkeyChallenge{}, ErrInvalidPasskeyChallenge
	}
	var challenge passkeyChallenge
	if err := json.Unmarshal([]byte(value), &challenge); err != nil {
		return passkeyChallenge{}, err
	}
	if challenge.Mode != mode {
		return passkeyChallenge{}, ErrInvalidPasskeyChallenge
	}
	return challenge, nil
}

func passkeyChallengeKey(token string) string {
	return "passkey:challenge:" + sha256Hex(token)
}

func passkeyName(raw string) (string, error) {
	name := SanitizeString(raw)
	if name == "" {
		return "", &ValidationError{Msg: "le nom de la passkey est requis"}
	}
	if utf8.RuneCountInString(name) > passkeyMaxNameLength {
		return "", &ValidationError{Msg: fmt.Sprintf("le nom de la passkey ne peut pas dépasser %d caractères", passkeyMaxNameLength)}
	}
	if !utf8.ValidString(name) || strings.ContainsFunc(name, isInvisible) {
		return "", &ValidationError{Msg: "le nom de la passkey contient des caractères non autorisés"}
	}
	return name, nil
}

// isInvisible reconnaît les caractères de contrôle et ceux qui changent le sens de lecture,
// avec lesquels un nom pourrait en imiter un autre. Le liant des emojis composés est permis.
func isInvisible(r rune) bool {
	return unicode.IsControl(r) || (unicode.Is(unicode.Cf, r) && r != '\u200d')
}

// knownTransports ne garde que les valeurs prévues : la liste vient du navigateur.
func knownTransports(received []protocol.AuthenticatorTransport) []string {
	transports := []string{}
	for _, known := range []protocol.AuthenticatorTransport{
		protocol.USB, protocol.NFC, protocol.BLE, protocol.SmartCard, protocol.Hybrid, protocol.Internal,
	} {
		if slices.Contains(received, known) {
			transports = append(transports, string(known))
		}
	}
	return transports
}

// logPasskeyRefusal ne journalise que la catégorie de l'erreur : ses détails contiennent le
// challenge et des parties de la réponse.
func logPasskeyRefusal(operation string, err error) {
	kind := "réponse illisible"
	var refusal *protocol.Error
	if errors.As(err, &refusal) {
		kind = refusal.Type
	}
	log.Printf("[Warning][passkey] %s: réponse refusée (%s)", operation, kind)
}
