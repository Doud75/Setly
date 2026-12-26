package apierror

import (
	"encoding/json"
	"net/http"
)

type AppError struct {
	Code       string
	Message    string
	HTTPStatus int
	IsUserError bool
}

func (e *AppError) Error() string {
	return e.Message
}

// Write sérialise une AppError en réponse JSON `{"error", "code"}`.
// Partagé par les handlers et les middlewares pour garantir que TOUTE
// réponse d'erreur du backend soit du JSON.
func Write(w http.ResponseWriter, e *AppError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.HTTPStatus)
	json.NewEncoder(w).Encode(map[string]string{
		"error": e.Message,
		"code":  e.Code,
	})
}

func NewUserError(code, message string, status int) *AppError {
	return &AppError{
		Code:        code,
		Message:     message,
		HTTPStatus:  status,
		IsUserError: true,
	}
}

func NewServerError(code, message string) *AppError {
	return &AppError{
		Code:        code,
		Message:     message,
		HTTPStatus:  http.StatusInternalServerError,
		IsUserError: false,
	}
}


func InvalidRequest(msg string) *AppError {
	return NewUserError(ErrInvalidRequest, msg, http.StatusBadRequest)
}

func InvalidCredentials() *AppError {
	return NewUserError(ErrInvalidCredentials, "Identifiant ou mot de passe incorrect.", http.StatusUnauthorized)
}

func UsernameTaken() *AppError {
	return NewUserError(ErrUsernameTaken, "Ce nom d'utilisateur est déjà pris.", http.StatusConflict)
}

func BandNameTaken() *AppError {
	return NewUserError(ErrBandNameTaken, "Ce nom de groupe existe déjà.", http.StatusConflict)
}

func ValidationFailed(msg string) *AppError {
	return NewUserError(ErrValidationFailed, msg, http.StatusBadRequest)
}

func NotFound(entity string) *AppError {
	return NewUserError(ErrNotFound, entity+" introuvable.", http.StatusNotFound)
}

func InvalidRefreshToken() *AppError {
	return NewUserError(ErrInvalidRefreshToken, "Token de rafraîchissement invalide ou expiré.", http.StatusUnauthorized)
}

func WrongCurrentPassword() *AppError {
	return NewUserError(ErrWrongCurrentPassword, "Le mot de passe actuel est incorrect.", http.StatusUnauthorized)
}

func InternalError(operation string) *AppError {
	return NewServerError(ErrInternal, "Une erreur interne s'est produite lors de: "+operation)
}

func Unauthorized(msg string) *AppError {
	return NewUserError(ErrUnauthorized, msg, http.StatusUnauthorized)
}

// SessionOutdated signale un JWT émis avant le dernier changement de mot de passe. Son
// code est distinct : le frontend doit renouveler la session ou renvoyer à la connexion.
func SessionOutdated() *AppError {
	return NewUserError(ErrSessionOutdated, "Votre mot de passe a changé depuis l'ouverture de cette session. Reconnectez-vous.", http.StatusUnauthorized)
}

func Forbidden(msg string) *AppError {
	return NewUserError(ErrForbidden, msg, http.StatusForbidden)
}

// InsufficientScope signale un token d'accès personnel valide, mais qui n'a pas
// le droit d'appeler la route. Distinct de Forbidden (appartenance, rôle).
func InsufficientScope(msg string) *AppError {
	return NewUserError(ErrInsufficientScope, msg, http.StatusForbidden)
}

// ServiceUnavailable signale qu'une dépendance externe ne répond pas.
func ServiceUnavailable(msg string) *AppError {
	return &AppError{Code: ErrServiceUnavailable, Message: msg, HTTPStatus: http.StatusServiceUnavailable}
}

func InvalidOAuthState() *AppError {
	return NewUserError(ErrInvalidOAuthState, "Cette tentative de connexion a expiré ou a déjà été utilisée. Réessayez.", http.StatusBadRequest)
}

func GoogleAuthFailed() *AppError {
	return NewUserError(ErrGoogleAuthFailed, "La connexion avec Google a échoué. Réessayez.", http.StatusUnauthorized)
}

func InvalidSignupToken() *AppError {
	return NewUserError(ErrInvalidSignupToken, "Cette inscription a expiré. Reconnectez-vous avec Google.", http.StatusBadRequest)
}

func IdentityTaken() *AppError {
	return NewUserError(ErrIdentityTaken, "Ce compte Google est déjà lié à un compte Setly.", http.StatusConflict)
}

func ProviderAlreadyLinked() *AppError {
	return NewUserError(ErrProviderAlreadyLinked, "Un compte Google est déjà lié à votre compte.", http.StatusConflict)
}

func LastLoginMethod() *AppError {
	return NewUserError(ErrLastLoginMethod, "Définissez un mot de passe avant de délier Google : sans mot de passe, c'est Google qui confirme vos actions.", http.StatusConflict)
}

func OtherGoogleAccount() *AppError {
	return NewUserError(ErrOtherGoogleAccount, "Ce n'est pas le compte Google lié à votre compte Setly.", http.StatusForbidden)
}

func GoogleConfirmationRequired() *AppError {
	return NewUserError(ErrGoogleConfirmationRequired, "Confirmez d'abord avec Google. Une confirmation est valable 10 minutes, une seule fois.", http.StatusForbidden)
}

// LastPasskey : même refus que LastLoginMethod, pour une passkey.
func LastPasskey() *AppError {
	return NewUserError(ErrLastLoginMethod, "Définissez un mot de passe ou ajoutez une autre passkey avant de supprimer celle-ci : c'est votre seul moyen de connexion.", http.StatusConflict)
}

// PasskeyLoginFailed est la seule réponse à une connexion refusée, quelle qu'en soit la
// raison : elle ne dit pas si le compte ou la passkey existe.
func PasskeyLoginFailed() *AppError {
	return NewUserError(ErrPasskeyLoginFailed, "La connexion par passkey a échoué. Réessayez ou utilisez votre mot de passe.", http.StatusUnauthorized)
}

func InvalidPasskeyChallenge() *AppError {
	return NewUserError(ErrInvalidPasskeyChallenge, "Cette demande a expiré ou a déjà été utilisée. Recommencez l'ajout.", http.StatusBadRequest)
}

func PasskeyRefused() *AppError {
	return NewUserError(ErrPasskeyRefused, "Cette passkey n'a pas pu être vérifiée. Recommencez l'ajout.", http.StatusBadRequest)
}

func PasskeyTaken() *AppError {
	return NewUserError(ErrPasskeyTaken, "Cette passkey est déjà enregistrée. Utilisez un autre appareil ou un autre gestionnaire de mots de passe.", http.StatusConflict)
}

func TooManyPasskeys() *AppError {
	return NewUserError(ErrTooManyPasskeys, "Vous avez déjà le nombre maximal de passkeys. Supprimez-en une avant d'en ajouter une autre.", http.StatusConflict)
}

func TooManyEmails() *AppError {
	return NewUserError(ErrRateLimited, "Trop d'emails demandés. Réessayez plus tard.", http.StatusTooManyRequests)
}

func NoPendingEmail() *AppError {
	return NewUserError(ErrNotFound, "Aucune adresse n'attend de confirmation. Saisissez-la à nouveau.", http.StatusNotFound)
}

func InvalidEmailToken() *AppError {
	return NewUserError(ErrInvalidEmailToken, "Ce lien n'est plus valable : il a expiré, a déjà été utilisé ou a été remplacé par un plus récent.", http.StatusBadRequest)
}

func InvalidPasswordReset() *AppError {
	return NewUserError(ErrInvalidPasswordReset, "Ce lien n'est plus valable : il a expiré, a déjà été utilisé ou a été remplacé par un plus récent.", http.StatusBadRequest)
}

func EmailTaken() *AppError {
	return NewUserError(ErrEmailTaken, "Cette adresse est déjà utilisée par un autre compte.", http.StatusConflict)
}

func TooManyPasswordAttempts() *AppError {
	return NewUserError(ErrRateLimited, "Trop de mots de passe incorrects. Réessayez dans quelques minutes.", http.StatusTooManyRequests)
}

const (
	ErrInvalidRequest      = "INVALID_REQUEST"
	ErrInvalidCredentials  = "INVALID_CREDENTIALS"
	ErrUsernameTaken       = "USERNAME_TAKEN"
	ErrBandNameTaken       = "BAND_NAME_TAKEN"
	ErrValidationFailed    = "VALIDATION_FAILED"
	ErrNotFound            = "NOT_FOUND"
	ErrInvalidRefreshToken = "INVALID_REFRESH_TOKEN"
	ErrWrongCurrentPassword = "WRONG_CURRENT_PASSWORD"
	ErrInternal            = "INTERNAL_ERROR"
	ErrUnauthorized        = "UNAUTHORIZED"
	ErrSessionOutdated     = "SESSION_OUTDATED"
	ErrForbidden           = "FORBIDDEN"
	ErrInsufficientScope   = "INSUFFICIENT_SCOPE"
	ErrRateLimited         = "RATE_LIMITED"
	ErrPasswordRequired    = "PASSWORD_REQUIRED"

	ErrServiceUnavailable    = "SERVICE_UNAVAILABLE"
	ErrInvalidOAuthState     = "INVALID_OAUTH_STATE"
	ErrGoogleAuthFailed      = "GOOGLE_AUTH_FAILED"
	ErrInvalidSignupToken    = "INVALID_SIGNUP_TOKEN"
	ErrIdentityTaken         = "IDENTITY_TAKEN"
	ErrProviderAlreadyLinked = "PROVIDER_ALREADY_LINKED"
	ErrLastLoginMethod       = "LAST_LOGIN_METHOD"
	ErrInvalidEmailToken     = "INVALID_EMAIL_TOKEN"
	ErrEmailTaken            = "EMAIL_TAKEN"

	ErrInvalidPasswordReset = "INVALID_PASSWORD_RESET"

	ErrOtherGoogleAccount         = "OTHER_GOOGLE_ACCOUNT"
	ErrGoogleConfirmationRequired = "GOOGLE_CONFIRMATION_REQUIRED"

	ErrPasskeyLoginFailed      = "PASSKEY_LOGIN_FAILED"
	ErrInvalidPasskeyChallenge = "INVALID_PASSKEY_CHALLENGE"
	ErrPasskeyRefused          = "PASSKEY_REFUSED"
	ErrPasskeyTaken            = "PASSKEY_TAKEN"
	ErrTooManyPasskeys         = "TOO_MANY_PASSKEYS"
)
