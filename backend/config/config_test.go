package config

import "testing"

func TestGoogleEnabled(t *testing.T) {
	testOptionalFeature(t, Config.GoogleEnabled, "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_REDIRECT_URL")
}

func TestEmailEnabled(t *testing.T) {
	testOptionalFeature(t, Config.EmailEnabled, "SMTP_HOST", "SMTP_PORT", "SMTP_USERNAME", "SMTP_PASSWORD", "SMTP_FROM", "ORIGIN")
}

func TestPasskeyEnabled(t *testing.T) {
	testOptionalFeature(t, Config.PasskeyEnabled, "WEBAUTHN_RP_ID", "WEBAUTHN_RP_ORIGINS", "WEBAUTHN_RP_NAME")
}

func testOptionalFeature(t *testing.T, enabled func(Config) bool, variables ...string) {
	t.Helper()
	setAll := func(t *testing.T) {
		t.Setenv("DATABASE_URL", "postgres://test")
		t.Setenv("JWT_SECRET", "secret")
		for _, name := range variables {
			t.Setenv(name, "valeur")
		}
	}

	t.Run("complète", func(t *testing.T) {
		setAll(t)
		if !enabled(Load()) {
			t.Error("désactivée malgré une configuration complète")
		}
	})
	for _, name := range variables {
		t.Run("sans "+name, func(t *testing.T) {
			setAll(t)
			t.Setenv(name, "")
			if enabled(Load()) {
				t.Error("activée malgré une configuration partielle")
			}
		})
	}
}

func TestLoad_SMTP(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test")
	t.Setenv("JWT_SECRET", "secret")
	for _, name := range []string{"SMTP_HOST", "SMTP_PORT", "SMTP_USERNAME", "SMTP_PASSWORD", "SMTP_FROM", "ORIGIN"} {
		t.Setenv(name, name)
	}
	c := Load()
	got := [...]string{c.SMTPHost, c.SMTPPort, c.SMTPUsername, c.SMTPPassword, c.SMTPFrom, c.PublicURL}
	if want := [...]string{"SMTP_HOST", "SMTP_PORT", "SMTP_USERNAME", "SMTP_PASSWORD", "SMTP_FROM", "ORIGIN"}; got != want {
		t.Errorf("configuration = %v, attendu %v", got, want)
	}
}

func TestLoad_WebAuthn(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://test")
	t.Setenv("JWT_SECRET", "secret")
	want := [...]string{"WEBAUTHN_RP_ID", "WEBAUTHN_RP_ORIGINS", "WEBAUTHN_RP_NAME"}
	for _, name := range want {
		t.Setenv(name, name)
	}
	c := Load()
	if got := [...]string{c.WebAuthnRPID, c.WebAuthnRPOrigins, c.WebAuthnRPName}; got != want {
		t.Errorf("configuration = %v, attendu %v", got, want)
	}
}
