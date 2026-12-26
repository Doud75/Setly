package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"setlist/api/apierror"
	"setlist/api/middleware"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/api/service"
	"setlist/cache"

	"go.uber.org/mock/gomock"
)

func TestMapPasskeyError(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{fmt.Errorf("%w: panne", cache.ErrUnavailable), http.StatusServiceUnavailable, apierror.ErrServiceUnavailable},
		{service.ErrPasskeyLoginFailed, http.StatusUnauthorized, apierror.ErrPasskeyLoginFailed},
		{service.ErrInvalidPasskeyChallenge, http.StatusBadRequest, apierror.ErrInvalidPasskeyChallenge},
		{service.ErrPasskeyRefused, http.StatusBadRequest, apierror.ErrPasskeyRefused},
		{service.ErrTooManyAttempts, http.StatusTooManyRequests, apierror.ErrRateLimited},
		{service.ErrWrongCurrentPassword, http.StatusUnauthorized, apierror.ErrWrongCurrentPassword},
		{repository.ErrPasskeyTaken, http.StatusConflict, apierror.ErrPasskeyTaken},
		{repository.ErrTooManyPasskeys, http.StatusConflict, apierror.ErrTooManyPasskeys},
		{repository.ErrPasskeyNotFound, http.StatusNotFound, apierror.ErrNotFound},
		{repository.ErrLastLoginMethod, http.StatusConflict, apierror.ErrLastLoginMethod},
		{repository.ErrSessionOutdated, http.StatusUnauthorized, apierror.ErrSessionOutdated},
		{errors.New("db down"), http.StatusInternalServerError, apierror.ErrInternal},
	}
	for _, tc := range cases {
		t.Run(tc.err.Error(), func(t *testing.T) {
			assertAppError(t, mapPasskeyError(tc.err, "test"), tc.wantStatus, tc.wantCode)
		})
	}
}

// Routes de gestion : l'identifiant vient de l'URL, le compte et la date de la session du JWT.
func TestPasskeyHandler_Management(t *testing.T) {
	ctrl := gomock.NewController(t)
	passkeys := mocks.NewMockUserPasskeyRepository(ctrl)
	users := mocks.NewMockUserRepository(ctrl)
	users.EXPECT().FindUserByID(gomock.Any(), 7).Return(model.User{ID: 7}, nil).AnyTimes()
	issuedAt := time.Now()
	used := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	passkeys.EXPECT().ListByUserID(gomock.Any(), 7).Return([]model.Passkey{{
		ID: 9, Name: "iPhone", CreatedAt: used, LastUsedAt: &used,
		Credential: model.PasskeyCredential{ID: []byte("secret"), PublicKey: []byte("secret")},
	}}, nil)
	passkeys.EXPECT().Rename(gomock.Any(), 7, 9, "Mac").Return(nil)
	passkeys.EXPECT().Rename(gomock.Any(), 7, 10, "Mac").Return(repository.ErrPasskeyNotFound)
	passkeys.EXPECT().Delete(gomock.Any(), 7, 9, false, gomock.Cond(issuedAt.Equal)).Return(nil)
	h := PasskeyHandler{PasskeyService: &service.PasskeyService{Users: service.UserService{UserRepo: users}, Passkeys: passkeys}}

	mux := http.NewServeMux()
	mux.Handle("GET /passkeys", Wrap(h.List))
	mux.Handle("PATCH /passkeys/{id}", Wrap(h.Rename))
	mux.Handle("DELETE /passkeys/{id}", Wrap(h.Delete))
	for _, c := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"GET", "/passkeys", "", 200, `[{"id":9,"name":"iPhone","created_at":"2026-01-02T03:04:05Z","last_used_at":"2026-01-02T03:04:05Z"}]`},
		{"PATCH", "/passkeys/9", `{"name":" Mac "}`, 204, ""},
		{"PATCH", "/passkeys/10", `{"name":"Mac"}`, 404, ""},
		{"PATCH", "/passkeys/abc", `{"name":"Mac"}`, 400, ""},
		{"PATCH", "/passkeys/9", `{"name":" "}`, 400, ""},
		{"DELETE", "/passkeys/9", `{}`, 204, ""},
	} {
		req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		ctx := context.WithValue(req.Context(), middleware.UserIDKey, 7)
		ctx = context.WithValue(ctx, middleware.SessionIssuedAtKey, issuedAt)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req.WithContext(ctx))
		if rec.Code != c.status || (c.want != "" && strings.TrimSpace(rec.Body.String()) != c.want) {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}
