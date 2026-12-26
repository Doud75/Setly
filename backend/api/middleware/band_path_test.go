package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"setlist/api/repository/mocks"
	"setlist/auth"

	"go.uber.org/mock/gomock"
)

func TestJWTAuth_PathBandMustMatchHeader(t *testing.T) {
	token, err := auth.GenerateJWT(testJWTSecret, 7)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{
		"/api/bands/1/members":  http.StatusOK,
		"/api/bands/2/members":  http.StatusBadRequest,
		"/api/bands/01/members": http.StatusBadRequest,
		"/api/bands/x/members":  http.StatusBadRequest,
		"/api/setlist":          http.StatusOK,
	} {
		t.Run(path, func(t *testing.T) {
			users := mocks.NewMockUserRepository(gomock.NewController(t))
			users.EXPECT().IsUserInBand(gomock.Any(), 7, 1).Return(true, nil).AnyTimes()
			users.EXPECT().GetPasswordChangedAt(gomock.Any(), 7).Return(nil, nil).AnyTimes()

			reached := false
			protected := JWTAuth(testJWTSecret, users, PATAuth{})(DenyPAT, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
			mux := http.NewServeMux()
			mux.Handle("GET /api/bands/{bandId}/members", protected)
			mux.Handle("GET /api/setlist", protected)

			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-Band-ID", "1")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != want || reached != (want == http.StatusOK) {
				t.Errorf("statut = %d, route atteinte = %v, attendu %d", rec.Code, reached, want)
			}
		})
	}
}
