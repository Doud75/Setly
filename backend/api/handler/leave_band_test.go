package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"setlist/api/middleware"
	"setlist/api/model"
	"setlist/api/repository/mocks"
	"setlist/api/service"

	"github.com/jackc/pgx/v5"
	"go.uber.org/mock/gomock"
)

// Le compte 7 a le groupe 1 actif et quitte le groupe 2. Tout appel au dépôt avec le
// groupe 1 ferait échouer le mock.
func TestBandHandler_LeaveBand_UsesPathBand(t *testing.T) {
	for name, tt := range map[string]struct {
		path  string
		setup func(users *mocks.MockUserRepository)
		want  int
	}{
		"membre": {"/api/bands/2/members/me", func(users *mocks.MockUserRepository) {
			users.EXPECT().GetUserRoleInBand(gomock.Any(), 7, 2).Return("member", nil)
			users.EXPECT().FindBandsWithRoleByUserID(gomock.Any(), 7).Return([]model.BandWithRole{{ID: 1, IsDefault: true}, {ID: 2}}, nil)
			users.EXPECT().RemoveUserFromBand(gomock.Any(), 2, 7).Return(nil)
		}, http.StatusNoContent},
		"dernier admin": {"/api/bands/2/members/me", func(users *mocks.MockUserRepository) {
			users.EXPECT().GetUserRoleInBand(gomock.Any(), 7, 2).Return("admin", nil)
			users.EXPECT().GetAdminCountInBand(gomock.Any(), 2).Return(1, nil)
		}, http.StatusConflict},
		"non membre": {"/api/bands/2/members/me", func(users *mocks.MockUserRepository) {
			users.EXPECT().GetUserRoleInBand(gomock.Any(), 7, 2).Return("", pgx.ErrNoRows)
		}, http.StatusBadRequest},
		"identifiant invalide": {"/api/bands/x/members/me", func(*mocks.MockUserRepository) {}, http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			users := mocks.NewMockUserRepository(gomock.NewController(t))
			tt.setup(users)
			h := BandHandler{UserService: service.UserService{UserRepo: users}}
			mux := http.NewServeMux()
			mux.Handle("DELETE /api/bands/{bandId}/members/me", Wrap(h.LeaveBand))

			ctx := context.WithValue(context.Background(), middleware.UserIDKey, 7)
			ctx = context.WithValue(ctx, middleware.BandIDKey, 1)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, tt.path, nil).WithContext(ctx))

			if rec.Code != tt.want {
				t.Errorf("statut = %d, attendu %d: %s", rec.Code, tt.want, rec.Body)
			}
		})
	}
}
