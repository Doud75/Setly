package config

import (
	"log"
	"os"
)

type Config struct {
	DatabaseURL      string
	JWTSecret        string
	RateLimitEnabled bool
	RedisURL         string
	TrustedProxies   string

	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURL  string

	SMTPHost     string
	SMTPPort     string
	SMTPUsername string
	SMTPPassword string
	SMTPFrom     string
	// PublicURL est l'adresse du site (ORIGIN, comme le frontend), pour les liens des emails.
	PublicURL string

	WebAuthnRPID string
	// WebAuthnRPOrigins : adresses du site, séparées par des virgules.
	WebAuthnRPOrigins string
	WebAuthnRPName    string
}

// GoogleEnabled indique si la connexion Google est configurée. Une configuration
// partielle la désactive.
func (c Config) GoogleEnabled() bool {
	return c.GoogleClientID != "" && c.GoogleClientSecret != "" && c.GoogleRedirectURL != ""
}

// EmailEnabled indique si l'envoi d'emails est configuré. Le frontend applique la même
// règle (isEmailEnabled) : les deux lisent le même `.env`.
func (c Config) EmailEnabled() bool {
	return c.SMTPHost != "" && c.SMTPPort != "" && c.SMTPUsername != "" && c.SMTPPassword != "" &&
		c.SMTPFrom != "" && c.PublicURL != ""
}

// PasskeyEnabled indique si les passkeys sont configurées. Une configuration remplie peut
// encore être invalide : voir newPasskeyService.
func (c Config) PasskeyEnabled() bool {
	return c.WebAuthnRPID != "" && c.WebAuthnRPOrigins != "" && c.WebAuthnRPName != ""
}

func Load() Config {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		log.Fatal("DATABASE_URL environment variable is not set")
	}

	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		log.Fatal("JWT_SECRET environment variable is not set")
	}

	rateLimitEnabled := true
	if val := os.Getenv("RATE_LIMIT_ENABLED"); val == "false" {
		rateLimitEnabled = false
	}

	trustedProxies := os.Getenv("TRUSTED_PROXIES")
	if trustedProxies == "" {
		trustedProxies = "127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
	}

	return Config{
		DatabaseURL:      dbURL,
		JWTSecret:        jwtSecret,
		RateLimitEnabled: rateLimitEnabled,
		RedisURL:         os.Getenv("REDIS_URL"),
		TrustedProxies:   trustedProxies,

		GoogleClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
		GoogleRedirectURL:  os.Getenv("GOOGLE_REDIRECT_URL"),

		SMTPHost:     os.Getenv("SMTP_HOST"),
		SMTPPort:     os.Getenv("SMTP_PORT"),
		SMTPUsername: os.Getenv("SMTP_USERNAME"),
		SMTPPassword: os.Getenv("SMTP_PASSWORD"),
		SMTPFrom:     os.Getenv("SMTP_FROM"),
		PublicURL:    os.Getenv("ORIGIN"),

		WebAuthnRPID:      os.Getenv("WEBAUTHN_RP_ID"),
		WebAuthnRPOrigins: os.Getenv("WEBAUTHN_RP_ORIGINS"),
		WebAuthnRPName:    os.Getenv("WEBAUTHN_RP_NAME"),
	}
}
