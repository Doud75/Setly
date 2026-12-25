package config

import "testing"

func TestGoogleEnabled(t *testing.T) {
	variables := []string{"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_REDIRECT_URL"}
	setAll := func(t *testing.T) {
		t.Setenv("DATABASE_URL", "postgres://test")
		t.Setenv("JWT_SECRET", "secret")
		for _, name := range variables {
			t.Setenv(name, "valeur")
		}
	}

	t.Run("complète", func(t *testing.T) {
		setAll(t)
		if !Load().GoogleEnabled() {
			t.Error("désactivée malgré une configuration complète")
		}
	})
	for _, name := range variables {
		t.Run("sans "+name, func(t *testing.T) {
			setAll(t)
			t.Setenv(name, "")
			if Load().GoogleEnabled() {
				t.Error("activée malgré une configuration partielle")
			}
		})
	}
}
