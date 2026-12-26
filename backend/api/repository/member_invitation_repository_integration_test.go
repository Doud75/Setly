package repository_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"setlist/api/middleware"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/auth"
)

const invitationRaceRounds = 20

func seedBand(t *testing.T, pool *pgxpool.Pool) (int, string) {
	t.Helper()
	var id int
	name := fmt.Sprintf("invitations-%d", time.Now().UnixNano())
	if err := pool.QueryRow(context.Background(), `INSERT INTO bands (name) VALUES ($1) RETURNING id`, name).Scan(&id); err != nil {
		t.Fatalf("création du groupe: %v", err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM bands WHERE id = $1`, id); err != nil {
			t.Errorf("nettoyage du groupe %d: %v", id, err)
		}
	})
	return id, name
}

func invite(t *testing.T, repo *repository.PgMemberInvitationRepository, bandID, userID, invitedBy int) {
	t.Helper()
	if err := repo.Create(context.Background(), bandID, userID, invitedBy); err != nil {
		t.Fatalf("invitation: %v", err)
	}
}

func pendingFor(t *testing.T, repo *repository.PgMemberInvitationRepository, bandID int) []model.PendingInvitation {
	t.Helper()
	list, err := repo.ListByBandID(context.Background(), bandID)
	if err != nil {
		t.Fatalf("liste du groupe: %v", err)
	}
	return list
}

// roleIn retourne le rôle du compte dans le groupe, ou "" s'il n'en est pas membre.
func roleIn(t *testing.T, pool *pgxpool.Pool, userID, bandID int) string {
	t.Helper()
	role, err := (&repository.PgUserRepository{DB: pool}).GetUserRoleInBand(context.Background(), userID, bandID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("lecture du rôle: %v", err)
	}
	return role
}

// together lance les fonctions en même temps et retourne leurs erreurs.
func together(fns ...func() error) []error {
	errs := make([]error, len(fns))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, fn := range fns {
		wg.Go(func() {
			<-start
			errs[i] = fn()
		})
	}
	close(start)
	wg.Wait()
	return errs
}

func TestMemberInvitations_IsolationAndAnswers(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	admin, adminName := seedUser(t, pool)
	guest, guestName := seedUser(t, pool)
	other, _ := seedUser(t, pool)
	band, bandName := seedBand(t, pool)
	otherBand, _ := seedBand(t, pool)

	invite(t, repo, band, guest, admin)

	pending := pendingFor(t, repo, band)
	if len(pending) != 1 || pending[0].Username != guestName || pending[0].CreatedAt.IsZero() {
		t.Fatalf("liste du groupe = %+v", pending)
	}
	id := pending[0].ID
	if list := pendingFor(t, repo, otherBand); list == nil || len(list) != 0 {
		t.Errorf("liste d'un autre groupe = %+v", list)
	}
	received, err := repo.ListByUserID(ctx, guest)
	if err != nil || len(received) != 1 || received[0].ID != id || received[0].BandName != bandName ||
		received[0].InvitedBy == nil || *received[0].InvitedBy != adminName {
		t.Errorf("invitations reçues = %+v, %v", received, err)
	}
	for _, userID := range []int{admin, other} {
		if list, err := repo.ListByUserID(ctx, userID); err != nil || list == nil || len(list) != 0 {
			t.Errorf("invitations du compte %d = %+v, %v", userID, list, err)
		}
		if _, err := repo.Accept(ctx, id, userID); !errors.Is(err, repository.ErrInvitationNotFound) {
			t.Errorf("acceptation par le compte %d: %v", userID, err)
		}
		if err := repo.Decline(ctx, id, userID); !errors.Is(err, repository.ErrInvitationNotFound) {
			t.Errorf("refus par le compte %d: %v", userID, err)
		}
	}
	if err := repo.Cancel(ctx, id, otherBand); !errors.Is(err, repository.ErrInvitationNotFound) {
		t.Errorf("annulation par un autre groupe: %v", err)
	}
	if len(pendingFor(t, repo, band)) != 1 || roleIn(t, pool, guest, band) != "" {
		t.Error("l'invitation a changé sans réponse de son destinataire")
	}

	// Refuser, annuler, puis réinviter à chaque fois.
	if err := repo.Decline(ctx, id, guest); err != nil {
		t.Errorf("refus: %v", err)
	}
	invite(t, repo, band, guest, admin)
	if err := repo.Cancel(ctx, pendingFor(t, repo, band)[0].ID, band); err != nil {
		t.Errorf("annulation: %v", err)
	}
	if len(pendingFor(t, repo, band)) != 0 || roleIn(t, pool, guest, band) != "" {
		t.Error("une invitation refusée ou annulée laisse une trace")
	}
	invite(t, repo, band, guest, admin)

	id = pendingFor(t, repo, band)[0].ID
	accepted, err := repo.Accept(ctx, id, guest)
	if err != nil || accepted.ID != band || accepted.Name != bandName {
		t.Errorf("acceptation = %+v, %v", accepted, err)
	}
	if role := roleIn(t, pool, guest, band); role != "member" {
		t.Errorf("rôle = %q", role)
	}
	if len(pendingFor(t, repo, band)) != 0 {
		t.Error("l'invitation acceptée est toujours en attente")
	}
	if _, err := repo.Accept(ctx, id, guest); !errors.Is(err, repository.ErrInvitationNotFound) {
		t.Errorf("seconde acceptation: %v", err)
	}
	if err := repo.Create(ctx, band, guest, admin); !errors.Is(err, repository.ErrAlreadyMember) {
		t.Errorf("invitation d'un membre: %v", err)
	}
}

type stubTokens struct{ userID int }

func (s stubTokens) Authenticate(context.Context, string) (model.APIToken, error) {
	return model.APIToken{UserID: s.userID, Scopes: []string{model.ScopeBandsRead}}, nil
}

func TestMemberInvitations_PendingGivesNoAccess(t *testing.T) {
	const secret = "secret-de-test"
	pool := newTestPool(t)
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	users := &repository.PgUserRepository{DB: pool}
	admin, _ := seedUser(t, pool)
	guest, _ := seedUser(t, pool)
	band, _ := seedBand(t, pool)
	invite(t, repo, band, guest, admin)

	jwt, err := auth.GenerateJWT(secret, guest)
	if err != nil {
		t.Fatal(err)
	}
	pat := middleware.NewPATAuth(stubTokens{guest}, middleware.NewRateLimiter(false, nil, nil))
	route := middleware.JWTAuth(secret, users, pat)(middleware.RequireScope(model.ScopeBandsRead),
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	access := func(token string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Band-ID", strconv.Itoa(band))
		rec := httptest.NewRecorder()
		route.ServeHTTP(rec, req)
		return rec.Code
	}
	tokens := []string{jwt, auth.APITokenPrefix + "x"}

	for i, token := range tokens {
		if status := access(token); status != http.StatusForbidden {
			t.Errorf("jeton %d, invitation en attente: statut %d", i, status)
		}
	}
	if members, err := users.GetMembersByBandID(context.Background(), band); err != nil || len(members) != 0 {
		t.Errorf("membres = %+v, %v", members, err)
	}

	if _, err := repo.Accept(context.Background(), pendingFor(t, repo, band)[0].ID, guest); err != nil {
		t.Fatal(err)
	}
	for i, token := range tokens {
		if status := access(token); status != http.StatusOK {
			t.Errorf("jeton %d, invitation acceptée: statut %d", i, status)
		}
	}
}

func TestMemberInvitations_Unique(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	first, firstName := seedUser(t, pool)
	second, _ := seedUser(t, pool)
	guest, _ := seedUser(t, pool)
	band, _ := seedBand(t, pool)

	invite(t, repo, band, guest, first)
	invite(t, repo, band, guest, second)
	if received, err := repo.ListByUserID(ctx, guest); err != nil || len(received) != 1 ||
		received[0].InvitedBy == nil || *received[0].InvitedBy != firstName {
		t.Errorf("après une réinvitation = %+v, %v", received, err)
	}

	_, err := pool.Exec(ctx, `INSERT INTO band_member_invitations (band_id, user_id) VALUES ($1, $2)`, band, guest)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		t.Errorf("doublon accepté par la base: %v", err)
	}

	for range invitationRaceRounds {
		if err := repo.Decline(ctx, pendingFor(t, repo, band)[0].ID, guest); err != nil {
			t.Fatal(err)
		}
		errs := together(
			func() error { return repo.Create(ctx, band, guest, first) },
			func() error { return repo.Create(ctx, band, guest, second) },
		)
		if err := errors.Join(errs...); err != nil {
			t.Fatalf("invitations simultanées: %v", err)
		}
		if count := len(pendingFor(t, repo, band)); count != 1 {
			t.Fatalf("%d invitations", count)
		}
	}
}

func TestMemberInvitations_Cascade(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	admin, _ := seedUser(t, pool)
	guest, _ := seedUser(t, pool)
	deletedGuest, _ := seedUser(t, pool)
	band, _ := seedBand(t, pool)
	deletedBand, _ := seedBand(t, pool)
	invite(t, repo, band, guest, admin)
	invite(t, repo, band, deletedGuest, admin)
	invite(t, repo, deletedBand, guest, admin)

	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1)`, []int{admin, deletedGuest}); err != nil {
		t.Fatalf("suppression des comptes: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM bands WHERE id = $1`, deletedBand); err != nil {
		t.Fatalf("suppression du groupe: %v", err)
	}

	received, err := repo.ListByUserID(ctx, guest)
	if err != nil || len(received) != 1 || received[0].InvitedBy != nil {
		t.Fatalf("invitations restantes = %+v, %v", received, err)
	}
	if count := len(pendingFor(t, repo, band)); count != 1 {
		t.Errorf("%d invitations dans le groupe, attendu 1", count)
	}
	if _, err := repo.Accept(ctx, received[0].ID, guest); err != nil {
		t.Errorf("acceptation sans le compte qui a invité: %v", err)
	}
}

func TestMemberInvitations_AcceptWhileCancelled(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	admin, _ := seedUser(t, pool)
	band, _ := seedBand(t, pool)

	for range invitationRaceRounds {
		guest, _ := seedUser(t, pool)
		invite(t, repo, band, guest, admin)
		id := pendingFor(t, repo, band)[0].ID

		errs := together(
			func() error { _, err := repo.Accept(ctx, id, guest); return err },
			func() error { return repo.Cancel(ctx, id, band) },
		)
		if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), repository.ErrInvitationNotFound) {
			t.Fatalf("erreurs = %v", errs)
		}
		if isMember := roleIn(t, pool, guest, band) != ""; isMember != (errs[0] == nil) {
			t.Fatalf("membre: %v, erreurs = %v", isMember, errs)
		}
		if len(pendingFor(t, repo, band)) != 0 {
			t.Fatal("l'invitation est toujours en attente")
		}
	}
}

func TestMemberInvitations_JoinByLink(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	users := &repository.PgUserRepository{DB: pool}
	admin, _ := seedUser(t, pool)
	guest, _ := seedUser(t, pool)
	band, _ := seedBand(t, pool)
	otherBand, _ := seedBand(t, pool)

	invite(t, repo, band, guest, admin)
	invite(t, repo, otherBand, guest, admin)
	if err := users.AddUserToBand(ctx, guest, band, "member"); err != nil {
		t.Fatalf("entrée par un lien: %v", err)
	}
	if len(pendingFor(t, repo, band)) != 0 || len(pendingFor(t, repo, otherBand)) != 1 {
		t.Error("seule l'invitation du groupe rejoint doit disparaître")
	}

	// Invitation créée pendant que la personne entre par un lien.
	for range invitationRaceRounds {
		guest, _ := seedUser(t, pool)
		errs := together(
			func() error { return users.AddUserToBand(ctx, guest, band, "member") },
			func() error { return repo.Create(ctx, band, guest, admin) },
		)
		if errs[0] != nil || (errs[1] != nil && !errors.Is(errs[1], repository.ErrAlreadyMember)) {
			t.Fatalf("erreurs = %v", errs)
		}
		if roleIn(t, pool, guest, band) == "" || len(pendingFor(t, repo, band)) != 0 {
			t.Fatal("un membre a une invitation en attente")
		}
	}
}

func TestAddUserToBand_AlreadyMember(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	users := &repository.PgUserRepository{DB: pool}
	admin, _ := seedUser(t, pool)
	guest, _ := seedUser(t, pool)
	band, _ := seedBand(t, pool)
	invite(t, repo, band, guest, admin)
	if _, err := pool.Exec(ctx, `INSERT INTO band_users (user_id, band_id, role) VALUES ($1, $2, 'admin')`, guest, band); err != nil {
		t.Fatal(err)
	}

	if err := users.AddUserToBand(ctx, guest, band, "member"); !errors.Is(err, repository.ErrAlreadyMember) {
		t.Errorf("entrée d'un membre: %v", err)
	}
	if role := roleIn(t, pool, guest, band); role != "admin" {
		t.Errorf("rôle = %q, attendu inchangé", role)
	}
	if len(pendingFor(t, repo, band)) != 0 {
		t.Error("l'invitation est toujours en attente")
	}
}

func TestAddUserToBand_WhileAccepting(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	users := &repository.PgUserRepository{DB: pool}
	admin, _ := seedUser(t, pool)
	band, _ := seedBand(t, pool)

	for range invitationRaceRounds {
		guest, _ := seedUser(t, pool)
		invite(t, repo, band, guest, admin)
		id := pendingFor(t, repo, band)[0].ID
		errs := together(
			func() error { return users.AddUserToBand(ctx, guest, band, "member") },
			func() error { _, err := repo.Accept(ctx, id, guest); return err },
		)
		// Le second arrivé trouve la personne déjà membre, ou son invitation consommée.
		joined := errs[0] == nil && errors.Is(errs[1], repository.ErrInvitationNotFound)
		accepted := errs[1] == nil && errors.Is(errs[0], repository.ErrAlreadyMember)
		if !joined && !accepted {
			t.Fatalf("erreurs = %v", errs)
		}
		if roleIn(t, pool, guest, band) != "member" || len(pendingFor(t, repo, band)) != 0 {
			t.Fatal("la personne doit être membre, sans invitation en attente")
		}
	}
}

func TestAddUserToBand_FirstBandBecomesDefault(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	users := &repository.PgUserRepository{DB: pool}
	admin, _ := seedUser(t, pool)
	first, _ := seedBand(t, pool)
	second, _ := seedBand(t, pool)

	defaults := func(userID int) (ids []int) {
		bands, err := users.FindBandsWithRoleByUserID(ctx, userID)
		if err != nil || len(bands) != 2 {
			t.Fatalf("groupes = %+v, %v", bands, err)
		}
		for _, b := range bands {
			if b.IsDefault {
				ids = append(ids, b.ID)
			}
		}
		return ids
	}

	guest, _ := seedUser(t, pool)
	for _, band := range []int{second, first} {
		if err := users.AddUserToBand(ctx, guest, band, "member"); err != nil {
			t.Fatal(err)
		}
	}
	if ids := defaults(guest); len(ids) != 1 || ids[0] != second {
		t.Errorf("groupes par défaut = %v, attendu [%d]", ids, second)
	}

	// Premier lien et première invitation en même temps, dans deux groupes.
	for range invitationRaceRounds {
		guest, _ := seedUser(t, pool)
		invite(t, repo, second, guest, admin)
		id := pendingFor(t, repo, second)[0].ID
		errs := together(
			func() error { return users.AddUserToBand(ctx, guest, first, "member") },
			func() error { _, err := repo.Accept(ctx, id, guest); return err },
		)
		if err := errors.Join(errs...); err != nil {
			t.Fatalf("entrées simultanées: %v", err)
		}
		if ids := defaults(guest); len(ids) != 1 {
			t.Fatalf("groupes par défaut = %v", ids)
		}
	}
}

func TestMemberInvitations_AcceptWhenAlreadyMember(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	admin, _ := seedUser(t, pool)
	guest, _ := seedUser(t, pool)
	band, _ := seedBand(t, pool)
	invite(t, repo, band, guest, admin)
	if _, err := pool.Exec(ctx, `INSERT INTO band_users (user_id, band_id, role) VALUES ($1, $2, 'admin')`, guest, band); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.Accept(ctx, pendingFor(t, repo, band)[0].ID, guest); err != nil {
		t.Errorf("acceptation: %v", err)
	}
	if role := roleIn(t, pool, guest, band); role != "admin" {
		t.Errorf("rôle = %q, attendu inchangé", role)
	}
	if len(pendingFor(t, repo, band)) != 0 {
		t.Error("l'invitation est toujours en attente")
	}
}

func TestMemberInvitations_FirstBandBecomesDefault(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	repo := &repository.PgMemberInvitationRepository{DB: pool}
	users := &repository.PgUserRepository{DB: pool}
	admin, _ := seedUser(t, pool)
	guest, _ := seedUser(t, pool)
	first, _ := seedBand(t, pool)
	second, _ := seedBand(t, pool)

	accept := func(userID, bandID int) error {
		_, err := repo.Accept(ctx, pendingFor(t, repo, bandID)[0].ID, userID)
		return err
	}
	defaults := func(userID int) (ids []int) {
		bands, err := users.FindBandsWithRoleByUserID(ctx, userID)
		if err != nil || len(bands) != 2 {
			t.Fatalf("groupes = %+v, %v", bands, err)
		}
		for _, b := range bands {
			if b.IsDefault {
				ids = append(ids, b.ID)
			}
		}
		return ids
	}

	for _, band := range []int{first, second} {
		invite(t, repo, band, guest, admin)
		if err := accept(guest, band); err != nil {
			t.Fatal(err)
		}
	}
	if ids := defaults(guest); len(ids) != 1 || ids[0] != first {
		t.Errorf("groupes par défaut = %v, attendu [%d]", ids, first)
	}

	// Deux premières invitations acceptées en même temps.
	for range invitationRaceRounds {
		guest, _ := seedUser(t, pool)
		invite(t, repo, first, guest, admin)
		invite(t, repo, second, guest, admin)
		firstID, secondID := pendingFor(t, repo, first)[0].ID, pendingFor(t, repo, second)[0].ID
		errs := together(
			func() error { _, err := repo.Accept(ctx, firstID, guest); return err },
			func() error { _, err := repo.Accept(ctx, secondID, guest); return err },
		)
		if err := errors.Join(errs...); err != nil {
			t.Fatalf("acceptations simultanées: %v", err)
		}
		if ids := defaults(guest); len(ids) != 1 {
			t.Fatalf("groupes par défaut = %v", ids)
		}
	}
}
