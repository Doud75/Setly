package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

const (
	// APITokenPrefix distingue un token d'accès personnel d'un JWT de session.
	APITokenPrefix = "setly_"

	apiTokenSecretBytes  = 32
	apiTokenVisibleChars = 6
)

// GenerateAPIToken retourne le token en clair et le préfixe affichable qui
// permet à l'utilisateur de le reconnaître. Le clair ne doit jamais être stocké.
func GenerateAPIToken() (token string, prefix string, err error) {
	secret := make([]byte, apiTokenSecretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", "", err
	}
	token = APITokenPrefix + base64.RawURLEncoding.EncodeToString(secret)
	return token, token[:len(APITokenPrefix)+apiTokenVisibleChars], nil
}

// HashAPIToken retourne le SHA-256 hexadécimal du token. Un hash rapide suffit :
// le secret porte 256 bits d'aléa et ne se devine pas.
func HashAPIToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
