package service

import (
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Longueurs des colonnes VARCHAR(n) correspondantes, voir db/migrations.
const (
	maxTitleLength    = 255 // songs.title, interludes.title, setlists.name
	maxAlbumLength    = 255
	maxSongKeyLength  = 10
	maxSpeakerLength  = 100
	maxBandNameLength = 100
)

func ValidateUsername(username string) error {
	username = strings.TrimSpace(username)
	if len(username) < 3 {
		return &ValidationError{Msg: "le nom d'utilisateur doit contenir au moins 3 caractères"}
	}
	if len(username) > 50 {
		return &ValidationError{Msg: "le nom d'utilisateur ne peut pas dépasser 50 caractères"}
	}
	matched, _ := regexp.MatchString("^[a-zA-Z0-9_]+$", username)
	if !matched {
		return &ValidationError{Msg: "le nom d'utilisateur ne peut contenir que des lettres, des chiffres et des underscores"}
	}
	return nil
}

func ValidatePassword(password string) error {
	if len(password) < 8 {
		return &ValidationError{Msg: "le mot de passe doit contenir au moins 8 caractères"}
	}
	var (
		hasUpper   bool
		hasNumber  bool
		hasSpecial bool
	)
	for _, char := range password {
		switch {
		case unicode.IsUpper(char):
			hasUpper = true
		case unicode.IsNumber(char):
			hasNumber = true
		case unicode.IsPunct(char) || unicode.IsSymbol(char):
			hasSpecial = true
		}
	}
	if !hasUpper {
		return &ValidationError{Msg: "le mot de passe doit contenir au moins une majuscule"}
	}
	if !hasNumber {
		return &ValidationError{Msg: "le mot de passe doit contenir au moins un chiffre"}
	}
	if !hasSpecial {
		return &ValidationError{Msg: "le mot de passe doit contenir au moins un caractère spécial"}
	}
	return nil
}

// Forme acceptée par <input type="email">, avec un domaine complet. ASCII seulement.
var emailPattern = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]{1,64}@" +
	`[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)+$`)

// ValidateEmail attend une adresse sans espaces autour.
func ValidateEmail(email string) error {
	// ParseAddress refuse en plus les points mal placés avant le « @ ».
	_, err := mail.ParseAddress(email)
	if err != nil || len(email) > 254 || !emailPattern.MatchString(email) {
		return &ValidationError{Msg: "l'adresse email n'est pas valide"}
	}
	return nil
}

// validateMaxLength compte des caractères et non des octets, comme VARCHAR(n) dans PostgreSQL.
func validateMaxLength(field, value string, max int) error {
	if utf8.RuneCountInString(value) > max {
		return &ValidationError{Msg: fmt.Sprintf("%s ne peut pas dépasser %d caractères.", field, max)}
	}
	return nil
}

func validateOptionalMaxLength(field string, value *string, max int) error {
	if value == nil {
		return nil
	}
	return validateMaxLength(field, *value, max)
}

// validateRequired renvoie errRequired si value est vide ou ne contient que des espaces.
func validateRequired(field, value string, max int, errRequired error) error {
	if strings.TrimSpace(value) == "" {
		return errRequired
	}
	return validateMaxLength(field, value, max)
}

func SanitizeString(s string) string {
	return strings.TrimSpace(s)
}
