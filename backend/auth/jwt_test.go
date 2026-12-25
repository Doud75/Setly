package auth

import (
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestPredatesPasswordChange(t *testing.T) {
	issueTime := func() time.Time {
		t.Helper()
		token, err := GenerateJWT("secret", 1)
		if err != nil {
			t.Fatal(err)
		}
		claims := &JWTClaims{}
		if _, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return []byte("secret"), nil }); err != nil {
			t.Fatal(err)
		}
		return claims.IssueTime()
	}

	// Avant et après dans la même seconde : `iat` seul ne les distinguerait pas.
	for time.Now().Nanosecond() > int(900*time.Millisecond) {
		time.Sleep(10 * time.Millisecond)
	}
	before := issueTime()
	time.Sleep(time.Millisecond)
	changedAt := time.Now().Truncate(time.Microsecond) // précision de PostgreSQL
	after := issueTime()

	if !PredatesPasswordChange(before, &changedAt) {
		t.Error("un JWT émis avant le changement devrait être refusé")
	}
	if PredatesPasswordChange(after, &changedAt) {
		t.Error("un JWT émis après le changement devrait être accepté")
	}
	if !PredatesPasswordChange(JWTClaims{}.IssueTime(), &changedAt) {
		t.Error("un JWT sans date d'émission devrait être refusé")
	}
	if PredatesPasswordChange(before, nil) || PredatesPasswordChange(time.Time{}, nil) {
		t.Error("sans changement de mot de passe, tout JWT devrait être accepté")
	}

	// JWT émis par une version antérieure : seulement `iat`.
	old := JWTClaims{RegisteredClaims: jwt.RegisteredClaims{IssuedAt: jwt.NewNumericDate(before)}}
	if old.IssueTime().IsZero() || !PredatesPasswordChange(old.IssueTime(), &changedAt) {
		t.Errorf("date d'émission = %v, attendu %v à la seconde près", old.IssueTime(), before)
	}
}

func TestCheckRefreshToken(t *testing.T) {
	ago := func(d time.Duration) *time.Time { return new(time.Now().Add(-d)) }
	later := time.Now().Add(time.Hour)

	for name, tt := range map[string]struct {
		expiresAt  time.Time
		replacedAt *time.Time
		want       error
	}{
		"actif":                          {later, nil, nil},
		"remplacé, délai de grâce":       {later, ago(RefreshTokenGracePeriod / 2), nil},
		"remplacé depuis trop longtemps": {later, ago(2 * RefreshTokenGracePeriod), ErrRefreshTokenAlreadyUsed},
		"expiré":                         {*ago(time.Minute), nil, ErrRefreshTokenExpired},
	} {
		t.Run(name, func(t *testing.T) {
			if err := CheckRefreshToken(tt.expiresAt, tt.replacedAt); !errors.Is(err, tt.want) {
				t.Errorf("erreur = %v, attendu %v", err, tt.want)
			}
		})
	}
}
