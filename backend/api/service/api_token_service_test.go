package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/auth"

	"go.uber.org/mock/gomock"
)

func newAPITokenService(t *testing.T) (APITokenService, *mocks.MockAPITokenRepository) {
	t.Helper()
	repo := mocks.NewMockAPITokenRepository(gomock.NewController(t))
	return APITokenService{APITokenRepo: repo}, repo
}

func ptr[T any](v T) *T { return &v }

func TestAPITokenService_Create(t *testing.T) {
	svc, repo := newAPITokenService(t)

	var stored model.APIToken
	repo.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, tok *model.APIToken, _ time.Time) error {
		tok.ID = 12
		stored = *tok
		return nil
	})

	created, err := svc.Create(context.Background(), 7, time.Now(), CreateAPITokenPayload{
		Name:          "  Mon script  ",
		Scopes:        []string{"songs:read", "setlists:write", "songs:read"},
		ExpiresInDays: ptr(365),
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// setly_ + 32 octets en base64url sans padding = 6 + 43 caractères.
	if !strings.HasPrefix(created.Token, "setly_") || len(created.Token) != 49 || strings.ContainsAny(created.Token, "=+/") {
		t.Errorf("format de token inattendu (longueur %d)", len(created.Token))
	}
	if stored.TokenHash != auth.HashAPIToken(created.Token) {
		t.Error("le hash stocké ne correspond pas au token")
	}
	if stored.Prefix != created.Token[:12] {
		t.Errorf("préfixe = %q", stored.Prefix)
	}
	if stored.UserID != 7 || stored.Name != "Mon script" {
		t.Errorf("token stocké inattendu: user %d, nom %q", stored.UserID, stored.Name)
	}
	if !slices.Equal(stored.Scopes, []string{"songs:read", "setlists:write"}) {
		t.Errorf("scopes = %v", stored.Scopes)
	}
	want := time.Now().Add(365 * 24 * time.Hour)
	if stored.ExpiresAt == nil || stored.ExpiresAt.Sub(want).Abs() > time.Minute {
		t.Errorf("expiration = %v, attendu ~%v", stored.ExpiresAt, want)
	}

	// Seule la structure de création sérialise le clair ; le hash ne sort jamais.
	metadata, _ := json.Marshal(stored)
	if strings.Contains(string(metadata), created.Token) || strings.Contains(string(metadata), stored.TokenHash) {
		t.Error("les métadonnées exposent le secret ou son hash")
	}
	response, _ := json.Marshal(created)
	if !strings.Contains(string(response), created.Token) || strings.Contains(string(response), stored.TokenHash) {
		t.Error("la réponse de création doit contenir le clair, pas le hash")
	}
}

func TestAPITokenService_Create_TokensAreUnique(t *testing.T) {
	svc, repo := newAPITokenService(t)
	repo.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(2)

	payload := CreateAPITokenPayload{Name: "a", Scopes: []string{"songs:read"}}
	first, err1 := svc.Create(context.Background(), 1, time.Now(), payload)
	second, err2 := svc.Create(context.Background(), 1, time.Now(), payload)
	if err1 != nil || err2 != nil {
		t.Fatalf("unexpected errors: %v, %v", err1, err2)
	}
	if first.Token == second.Token {
		t.Error("deux tokens identiques générés")
	}
	if first.ExpiresAt != nil {
		t.Errorf("sans durée, expires_at doit être null, obtenu %v", first.ExpiresAt)
	}
}

func TestAPITokenService_Create_Validation(t *testing.T) {
	read := []string{"songs:read"}
	tests := []struct {
		name    string
		payload CreateAPITokenPayload
		wantErr bool
	}{
		{"nom vide", CreateAPITokenPayload{Name: "   ", Scopes: read}, true},
		{"nom de 101 caractères", CreateAPITokenPayload{Name: strings.Repeat("é", 101), Scopes: read}, true},
		{"nom de 100 caractères accentués", CreateAPITokenPayload{Name: strings.Repeat("é", 100), Scopes: read}, false},
		{"octet nul dans le nom", CreateAPITokenPayload{Name: "a\x00b", Scopes: read}, true},
		{"aucun scope", CreateAPITokenPayload{Name: "a"}, true},
		{"scope inconnu", CreateAPITokenPayload{Name: "a", Scopes: []string{"songs:read", "bands:write"}}, true},
		{"durée 0", CreateAPITokenPayload{Name: "a", Scopes: read, ExpiresInDays: ptr(0)}, true},
		{"durée négative", CreateAPITokenPayload{Name: "a", Scopes: read, ExpiresInDays: ptr(-1)}, true},
		{"durée 366", CreateAPITokenPayload{Name: "a", Scopes: read, ExpiresInDays: ptr(366)}, true},
		{"durée 1", CreateAPITokenPayload{Name: "a", Scopes: read, ExpiresInDays: ptr(1)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newAPITokenService(t)
			if !tt.wantErr {
				repo.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
			}
			_, err := svc.Create(context.Background(), 1, time.Now(), tt.payload)
			var ve *ValidationError
			if got := errors.As(err, &ve); got != tt.wantErr {
				t.Errorf("erreur de validation = %v (%v), attendu %v", got, err, tt.wantErr)
			}
		})
	}
}

func TestAPITokenService_Authenticate(t *testing.T) {
	const clear = "setly_secret"
	now := time.Now()
	dbErr := errors.New("db down")

	tests := []struct {
		name      string
		token     model.APIToken
		findErr   error
		wantTouch bool
		touchErr  error
		wantErr   error
	}{
		{name: "valide, jamais utilisé", wantTouch: true},
		{name: "valide, non expiré", token: model.APIToken{ExpiresAt: ptr(now.Add(time.Minute))}, wantTouch: true},
		{name: "utilisé il y a moins d'une minute", token: model.APIToken{LastUsedAt: ptr(now.Add(-30 * time.Second))}},
		{name: "utilisé il y a plus d'une minute", token: model.APIToken{LastUsedAt: ptr(now.Add(-61 * time.Second))}, wantTouch: true},
		{name: "échec de last_used_at toléré", wantTouch: true, touchErr: dbErr},
		{name: "expiré", token: model.APIToken{ExpiresAt: ptr(now.Add(-time.Second))}, wantErr: ErrInvalidAPIToken},
		{name: "révoqué", token: model.APIToken{RevokedAt: ptr(now)}, wantErr: ErrInvalidAPIToken},
		{name: "inconnu", findErr: repository.ErrAPITokenNotFound, wantErr: ErrInvalidAPIToken},
		{name: "panne de base", findErr: dbErr, wantErr: dbErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newAPITokenService(t)
			tt.token.ID = 3
			repo.EXPECT().FindByHash(gomock.Any(), auth.HashAPIToken(clear)).Return(tt.token, tt.findErr)
			if tt.wantTouch {
				repo.EXPECT().TouchLastUsed(gomock.Any(), 3).Return(tt.touchErr)
			}

			_, err := svc.Authenticate(context.Background(), clear)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("erreur = %v, attendu %v", err, tt.wantErr)
			}
		})
	}
}

func TestAPIToken_HasScope(t *testing.T) {
	covered := map[string][]string{
		"songs:read":       {"songs:read"},
		"songs:write":      {"songs:read", "songs:write"},
		"setlists:read":    {"setlists:read"},
		"setlists:write":   {"setlists:read", "setlists:write"},
		"bands:read":       {"bands:read"},
		"interludes:read":  {"interludes:read"},
		"interludes:write": {"interludes:read", "interludes:write"},
	}
	for _, held := range model.APITokenScopes {
		token := model.APIToken{Scopes: []string{held}}
		for _, required := range model.APITokenScopes {
			if got, want := token.HasScope(required), slices.Contains(covered[held], required); got != want {
				t.Errorf("token %s, scope requis %s: %v, attendu %v", held, required, got, want)
			}
		}
	}
}
