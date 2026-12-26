package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	AccessTokenDuration  = 30 * time.Minute
	RefreshTokenDuration = 180 * 24 * time.Hour

	// RefreshTokenGracePeriod tolère les refresh concurrents portant le même token.
	RefreshTokenGracePeriod = 60 * time.Second

	// MaxUserSessions borne le nombre de refresh tokens actifs par utilisateur.
	MaxUserSessions = 10
)

var (
	ErrRefreshTokenExpired     = errors.New("refresh token expired")
	ErrRefreshTokenAlreadyUsed = errors.New("refresh token already used")
)

// JWTClaims complète `iat`, à la seconde près, par IssuedAtMicro : un JWT émis juste
// après un changement de mot de passe se distingue ainsi de ceux émis juste avant.
type JWTClaims struct {
	UserID        int   `json:"user_id"`
	IssuedAtMicro int64 `json:"iat_us,omitempty"`
	jwt.RegisteredClaims
}

// IssueTime retourne la date d'émission, ou la valeur zéro si le JWT n'en porte pas.
func (c JWTClaims) IssueTime() time.Time {
	if c.IssuedAtMicro != 0 {
		return time.UnixMicro(c.IssuedAtMicro)
	}
	if c.IssuedAt != nil {
		return c.IssuedAt.Time
	}
	return time.Time{}
}

// PredatesPasswordChange indique si une session a été émise avant le dernier changement
// de mot de passe (nil : jamais changé). Une date d'émission inconnue vaut « avant ».
func PredatesPasswordChange(issuedAt time.Time, changedAt *time.Time) bool {
	return changedAt != nil && issuedAt.Before(*changedAt)
}

// CheckRefreshToken applique les règles d'acceptation d'un refresh token : ni expiré,
// ni remplacé depuis plus longtemps que le délai de grâce.
func CheckRefreshToken(expiresAt time.Time, replacedAt *time.Time) error {
	if time.Now().After(expiresAt) {
		return ErrRefreshTokenExpired
	}
	if replacedAt != nil && time.Since(*replacedAt) > RefreshTokenGracePeriod {
		return ErrRefreshTokenAlreadyUsed
	}
	return nil
}

func GenerateJWT(secretKey string, userID int) (string, error) {
	now := time.Now()
	claims := JWTClaims{
		UserID:        userID,
		IssuedAtMicro: now.UnixMicro(),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(now.Add(AccessTokenDuration)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secretKey))
}

func GenerateRefreshToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(bytes), nil
}

func HashRefreshToken(token string) (string, error) {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:]), nil
}

func VerifyRefreshToken(token, hash string) bool {
	h, err := HashRefreshToken(token)
	if err != nil {
		return false
	}
	return h == hash
}
