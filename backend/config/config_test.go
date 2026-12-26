package config

import "testing"

func TestGoogleEnabled(t *testing.T) {
	testOptionalFeature(t, Config.GoogleEnabled, "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_REDIRECT_URL")
}

func TestEmailEnabled(t *testing.T) {
	testOptionalFeature(t, Config.EmailEnabled, "SMTP_HOST", "SMTP_PORT", "SMTP_USERNAME", "SMTP_PASSWORD", "SMTP_FROM", "ORIGIN")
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
