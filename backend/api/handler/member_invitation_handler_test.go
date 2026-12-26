package handler

import (
	"context"
	"errors"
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

	"github.com/jackc/pgx/v5"
	"go.uber.org/mock/gomock"
)

const (
	sessionUserID = 42
	activeBandID  = 5
)

// call exécute le handler comme le ferait la route : compte et groupe viennent du
// contexte posé par les middlewares, `id` du chemin.
func call(h HandlerFunc, id, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/?user_id=1&band_id=1", strings.NewReader(body))
	req.SetPathValue("id", id)
	req.SetPathValue("bandId", "1")
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, sessionUserID)
	ctx = context.WithValue(ctx, middleware.BandIDKey, activeBandID)
	rec := httptest.NewRecorder()
	Wrap(h)(rec, req.WithContext(ctx))
	return rec
}

func assertResponse(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != status || got != body {
		t.Errorf("réponse %d %s, attendu %d %s", rec.Code, got, status, body)
	}
}

func newMemberInvitationHandler(t *testing.T) (InvitationHandler, *mocks.MockMemberInvitationRepository) {
	repo := mocks.NewMockMemberInvitationRepository(gomock.NewController(t))
	return InvitationHandler{InvitationService: service.InvitationService{MemberInvitationRepo: repo}}, repo
}

func TestInvitationHandler_ReceivedInvitations(t *testing.T) {
	h, repo := newMemberInvitationHandler(t)
	admin := "admin"

	repo.EXPECT().ListByUserID(gomock.Any(), sessionUserID).Return([]model.ReceivedInvitation{
		{ID: 3, BandName: "Les Rockers", InvitedBy: &admin}, {ID: 2, BandName: "Duo"},
	}, nil)
	assertResponse(t, call(h.ListReceived, "", ""), http.StatusOK,
		`[{"id":3,"band_name":"Les Rockers","invited_by":"admin"},{"id":2,"band_name":"Duo","invited_by":null}]`)

	repo.EXPECT().Accept(gomock.Any(), 3, sessionUserID).Return(model.Band{ID: 9, Name: "Les Rockers"}, nil)
	assertResponse(t, call(h.AcceptReceived, "3", `{"user_id":1}`), http.StatusOK,
		`{"success":true,"band_id":9,"band_name":"Les Rockers"}`)

	repo.EXPECT().Decline(gomock.Any(), 3, sessionUserID).Return(nil)
	assertResponse(t, call(h.DeclineReceived, "3", `{"user_id":1}`), http.StatusNoContent, "")
}

func TestInvitationHandler_PendingInvitations(t *testing.T) {
	h, repo := newMemberInvitationHandler(t)
	createdAt := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

	repo.EXPECT().ListByBandID(gomock.Any(), activeBandID).Return([]model.PendingInvitation{
		{ID: 3, Username: "zoe", CreatedAt: createdAt},
	}, nil)
	assertResponse(t, call(h.ListPending, "", ""), http.StatusOK,
		`[{"id":3,"username":"zoe","created_at":"2026-12-26T10:00:00Z"}]`)

	repo.EXPECT().Cancel(gomock.Any(), 3, activeBandID).Return(nil)
	assertResponse(t, call(h.CancelPending, "3", ""), http.StatusNoContent, "")
}

func TestInvitationHandler_MemberInvitationErrors(t *testing.T) {
	h, repo := newMemberInvitationHandler(t)
	actions := map[string]struct {
		handler HandlerFunc
		fail    func(error)
	}{
		"accepter": {h.AcceptReceived, func(err error) {
			repo.EXPECT().Accept(gomock.Any(), 3, sessionUserID).Return(model.Band{}, err)
		}},
		"refuser": {h.DeclineReceived, func(err error) {
			repo.EXPECT().Decline(gomock.Any(), 3, sessionUserID).Return(err)
		}},
		"annuler": {h.CancelPending, func(err error) {
			repo.EXPECT().Cancel(gomock.Any(), 3, activeBandID).Return(err)
		}},
	}
	for name, action := range actions {
		t.Run(name, func(t *testing.T) {
			action.fail(repository.ErrInvitationNotFound)
			assertResponse(t, call(action.handler, "3", ""), http.StatusNotFound,
				`{"code":"`+apierror.ErrNotFound+`","error":"Invitation introuvable"}`)

			action.fail(errors.New("db down"))
			if rec := call(action.handler, "3", ""); rec.Code != http.StatusInternalServerError {
				t.Errorf("panne: statut %d", rec.Code)
			}
			if rec := call(action.handler, "abc", ""); rec.Code != http.StatusBadRequest {
				t.Errorf("identifiant invalide: statut %d", rec.Code)
			}
		})
	}
}

func TestBandHandler_InviteMember(t *testing.T) {
	ctrl := gomock.NewController(t)
	users := mocks.NewMockUserRepository(ctrl)
	invitations := mocks.NewMockMemberInvitationRepository(ctrl)
	h := BandHandler{UserService: service.UserService{UserRepo: users, MemberInvitationRepo: invitations}}
	createdAt := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

	users.EXPECT().FindUserByUsername(gomock.Any(), "zoe").Return(model.User{ID: 8, Username: "zoe"}, nil)
	users.EXPECT().IsUserInBand(gomock.Any(), 8, activeBandID).Return(false, nil)
	invitations.EXPECT().Create(gomock.Any(), activeBandID, 8, sessionUserID).Return(nil)
	assertResponse(t, call(h.InviteMember, "", `{"username":"zoe"}`), http.StatusCreated,
		`{"status":"invited","username":"zoe"}`)

	users.EXPECT().FindUserByUsername(gomock.Any(), "neo").Return(model.User{}, pgx.ErrNoRows)
	users.EXPECT().CreateUserAndAddToBand(gomock.Any(), activeBandID, "neo", gomock.Any(), "member").
		Return(model.User{ID: 9, Username: "neo", CreatedAt: createdAt}, nil)
	assertResponse(t, call(h.InviteMember, "", `{"username":"neo","password":"StrongPass1!"}`), http.StatusCreated,
		`{"status":"added","username":"neo","id":9,"created_at":"2026-12-26T10:00:00Z"}`)
}
