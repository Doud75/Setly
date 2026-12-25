package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"setlist/api/apierror"
	"setlist/api/middleware"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/api/service"

	"go.uber.org/mock/gomock"
)

func newAPITokenHandler(t *testing.T) (APITokenHandler, *mocks.MockAPITokenRepository) {
	t.Helper()
	repo := mocks.NewMockAPITokenRepository(gomock.NewController(t))
	return APITokenHandler{APITokenService: service.APITokenService{APITokenRepo: repo}}, repo
}

func serveAPIToken(h HandlerFunc, method, body, id string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/user/api-tokens", strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, 7))
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	Wrap(h)(rec, req)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("réponse d'erreur illisible: %v", err)
	}
	return body["code"]
}

func TestAPITokenHandler_Create(t *testing.T) {
	h, repo := newAPITokenHandler(t)
	repo.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil)

	rec := serveAPIToken(h.Create, http.MethodPost, `{"name":"script","scopes":["songs:read"],"expires_in_days":null}`, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("statut = %d", rec.Code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	var body map[string]any
	json.Unmarshal(rec.Body.Bytes(), &body)
	if token, _ := body["token"].(string); !strings.HasPrefix(token, "setly_") {
		t.Error("token en clair absent de la réponse")
	}
	if expiresAt, present := body["expires_at"]; !present || expiresAt != nil {
		t.Errorf("expires_at = %v (présent: %v), attendu null", expiresAt, present)
	}
	for _, key := range []string{"id", "name", "prefix", "scopes", "created_at", "last_used_at"} {
		if _, ok := body[key]; !ok {
			t.Errorf("champ %s absent", key)
		}
	}
}

func TestAPITokenHandler_Create_Invalid(t *testing.T) {
	h, _ := newAPITokenHandler(t)
	rec := serveAPIToken(h.Create, http.MethodPost, `{"name":"script","scopes":["admin"]}`, "")
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != apierror.ErrValidationFailed {
		t.Errorf("obtenu %d %s", rec.Code, rec.Body)
	}
}

func TestAPITokenHandler_List(t *testing.T) {
	h, repo := newAPITokenHandler(t)
	repo.EXPECT().ListActiveByUserID(gomock.Any(), 7).Return(nil, nil)
	if rec := serveAPIToken(h.List, http.MethodGet, "", ""); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("liste vide: %d %s", rec.Code, rec.Body)
	}

	repo.EXPECT().ListActiveByUserID(gomock.Any(), 7).
		Return([]model.APIToken{{ID: 1, Prefix: "setly_abcdef", TokenHash: "le-hash"}}, nil)
	rec := serveAPIToken(h.List, http.MethodGet, "", "")
	if body := rec.Body.String(); !strings.Contains(body, "setly_abcdef") || strings.Contains(body, "le-hash") || strings.Contains(body, `"token"`) {
		t.Errorf("liste inattendue: %s", body)
	}
}

func TestAPITokenHandler_Revoke(t *testing.T) {
	tests := []struct {
		name       string
		id         string
		repoErr    error
		wantStatus int
	}{
		{"succès", "3", nil, http.StatusNoContent},
		{"autre compte, inconnu ou déjà révoqué", "3", repository.ErrAPITokenNotFound, http.StatusNotFound},
		{"panne", "3", errors.New("db down"), http.StatusInternalServerError},
		{"identifiant invalide", "abc", nil, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, repo := newAPITokenHandler(t)
			if tt.id == "3" {
				repo.EXPECT().Revoke(gomock.Any(), 7, 3).Return(tt.repoErr)
			}
			if rec := serveAPIToken(h.Revoke, http.MethodDelete, "", tt.id); rec.Code != tt.wantStatus {
				t.Errorf("statut = %d, attendu %d", rec.Code, tt.wantStatus)
			}
		})
	}
}
