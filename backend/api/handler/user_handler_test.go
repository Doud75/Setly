package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"setlist/api/apierror"
	"setlist/api/middleware"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/api/service"
	"setlist/auth"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.uber.org/mock/gomock"
)

func newTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { client.Close() })
	return client
}

func serveUpdatePassword(users repository.UserRepository, client *redis.Client, body string) *httptest.ResponseRecorder {
	h := UserHandler{UserService: service.UserService{UserRepo: users, JWTSecret: "testsecret", Redis: client}}
	req := httptest.NewRequest(http.MethodPut, "/api/user/password", strings.NewReader(body))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, 7))
	rec := httptest.NewRecorder()
	Wrap(h.UpdatePassword)(rec, req)
	return rec
}

func sortedKeys(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("objet JSON illisible %s: %v", raw, err)
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func TestUserHandler_UpdatePassword(t *testing.T) {
	hash, err := auth.HashPassword("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	const body = `{"current_password":"Password123!","new_password":"NewPassword123!","refresh_token":"device"}`
	deviceHash, _ := auth.HashRefreshToken("device")

	for name, opened := range map[string]bool{"session ouverte": true, "aucune session": false} {
		t.Run(name, func(t *testing.T) {
			users := mocks.NewMockUserRepository(gomock.NewController(t))
			users.EXPECT().FindUserByID(gomock.Any(), 7).Return(model.User{ID: 7, PasswordHash: hash}, nil)
			users.EXPECT().FindBandsWithRoleByUserID(gomock.Any(), 7).Return([]model.BandWithRole{{ID: 3}}, nil)
			users.EXPECT().ChangePassword(gomock.Any(), gomock.Cond(func(c model.PasswordChange) bool {
				return c.PresentedTokenHash == deviceHash
			})).Return(opened, nil)

			rec := serveUpdatePassword(users, newTestRedis(t), body)
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("statut %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
			}
			if keys := sortedKeys(t, rec.Body.Bytes()); !slices.Equal(keys, []string{"message", "session"}) {
				t.Errorf("clés = %v", keys)
			}
			var response map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if !opened {
				if string(response["session"]) != "null" {
					t.Errorf("session = %s, attendu null", response["session"])
				}
				return
			}
			if keys := sortedKeys(t, response["session"]); !slices.Equal(keys, []string{"bands", "default_band_id", "refresh_token", "token"}) {
				t.Errorf("clés de la session = %v", keys)
			}
		})
	}

	t.Run("mauvais mot de passe actuel", func(t *testing.T) {
		users := mocks.NewMockUserRepository(gomock.NewController(t))
		users.EXPECT().FindUserByID(gomock.Any(), 7).Return(model.User{ID: 7, PasswordHash: hash}, nil).Times(6)
		client := newTestRedis(t)
		wrong := strings.Replace(body, "Password123!", "faux", 1)
		for range 5 {
			rec := serveUpdatePassword(users, client, wrong)
			if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != apierror.ErrWrongCurrentPassword {
				t.Errorf("obtenu %d %s", rec.Code, rec.Body)
			}
		}
		if rec := serveUpdatePassword(users, client, body); rec.Code != http.StatusTooManyRequests || errorCode(t, rec) != apierror.ErrRateLimited {
			t.Errorf("après 5 échecs: %d %s", rec.Code, rec.Body)
		}
	})
}
