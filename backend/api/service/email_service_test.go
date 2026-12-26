package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/cache"
	"setlist/mailer"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"go.uber.org/mock/gomock"
)

const (
	zoeEmail = "Zoe@exemple.test"
	oldEmail = "ancienne@exemple.test"
	sitePage = "https://setly.test/confirm-email#"
)

type fakeSender struct {
	sent      []mailer.Message
	rehearsed []string
	err       error
}

func (f *fakeSender) Rehearse(_ context.Context, to string) error {
	f.rehearsed = append(f.rehearsed, to)
	return f.err
}

func (f *fakeSender) Send(_ context.Context, message mailer.Message) error {
	f.sent = append(f.sent, message)
	return f.err
}

type emailFixture struct {
	*EmailService
	sender     *fakeSender
	redis      *miniredis.Miniredis
	users      *mocks.MockUserRepository
	sessions   *mocks.MockRefreshTokenRepository
	emails     *mocks.MockUserEmailRepository
	background []func() // tâches lancées sans attendre
	pauses     []time.Duration
	logs       bytes.Buffer
}

var requester = EmailRequester{UserID: 1, SessionIssuedAt: time.Now().Add(-time.Minute), IP: "203.0.113.1"}

func newEmailFixture(t *testing.T) *emailFixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { client.Close() })
	f := &emailFixture{
		sender:   &fakeSender{},
		redis:    mr,
		users:    mocks.NewMockUserRepository(ctrl),
		sessions: mocks.NewMockRefreshTokenRepository(ctrl),
		emails:   mocks.NewMockUserEmailRepository(ctrl),
	}
	f.EmailService = &EmailService{
		Users: f.users, Emails: f.emails, Sender: f.sender, Redis: client, PublicURL: "https://setly.test",
		Background: func(task func()) { f.background = append(f.background, task) },
		Pause:      func(_ context.Context, d time.Duration) { f.pauses = append(f.pauses, d) },
	}
	log.SetOutput(&f.logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return f
}

// withoutPassword simule un compte créé avec Google.
func (f *emailFixture) withoutPassword() {
	f.users.EXPECT().FindUserByID(gomock.Any(), 1).Return(model.User{ID: 1, Username: "zoe"}, nil).AnyTimes()
}

func (f *emailFixture) anyAccountWithoutPassword() {
	f.users.EXPECT().FindUserByID(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id int) (model.User, error) {
		return model.User{ID: id, Username: "zoe"}, nil
	}).AnyTimes()
}

func (f *emailFixture) withPassword(t *testing.T) {
	t.Helper()
	hash, err := hashPasswordForTest("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	f.users.EXPECT().FindUserByID(gomock.Any(), 1).Return(model.User{ID: 1, Username: "zoe", PasswordHash: hash}, nil).AnyTimes()
}

func (f *emailFixture) runBackground() {
	for _, task := range f.background {
		task()
	}
	f.background = nil
}

func emailPayload(email, password string) EmailPayload {
	return EmailPayload{Email: email, AccountConfirmationPayload: AccountConfirmationPayload{PasswordConfirmationPayload: PasswordConfirmationPayload{password}}}
}

// confirmed remplace le passage par Google d'un compte sans mot de passe.
func (f *emailFixture) confirmed(t *testing.T, userID int, email string) EmailPayload {
	t.Helper()
	token, err := storeGoogleConfirmation(context.Background(), f.Redis, googleConfirmation{UserID: userID, Action: ActionChangeEmail})
	if err != nil {
		t.Fatal(err)
	}
	return EmailPayload{Email: email, AccountConfirmationPayload: AccountConfirmationPayload{GoogleConfirmation: token}}
}

// tokenOf extrait le token du lien, seul dans le fragment.
func tokenOf(t *testing.T, message mailer.Message) string {
	t.Helper()
	match := regexp.MustCompile(regexp.QuoteMeta(sitePage) + `([A-Z2-7]{26,})\n`).FindStringSubmatch(message.Body)
	if match == nil {
		t.Fatalf("lien absent: %q", message.Body)
	}
	return match[1]
}

func TestEmailService_Request(t *testing.T) {
	f := newEmailFixture(t)
	f.withPassword(t)
	ctx := context.Background()

	var saved []model.EmailConfirmation
	f.emails.EXPECT().SavePending(ctx, 1, gomock.Any(), requester.SessionIssuedAt).Times(2).
		DoAndReturn(func(_ context.Context, _ int, pending model.EmailConfirmation, _ time.Time) error {
			if len(f.sender.sent) != len(saved) {
				t.Error("email envoyé avant l'enregistrement de la demande")
			}
			saved = append(saved, pending)
			return nil
		})
	for range 2 {
		response, err := f.Request(ctx, requester, emailPayload("  "+zoeEmail+" ", "Password123!"))
		if err != nil || !response.Sent {
			t.Fatalf("%+v, %v", response, err)
		}
	}

	for i, message := range f.sender.sent {
		token := tokenOf(t, message)
		if message.To != zoeEmail || !strings.Contains(message.Body, "« zoe »") {
			t.Errorf("message = %+v", message)
		}
		if saved[i].Email != zoeEmail || saved[i].TokenHash != sha256Hex(token) {
			t.Errorf("demande = %+v", saved[i])
		}
		if (time.Until(saved[i].ExpiresAt) - 24*time.Hour).Abs() > time.Minute {
			t.Errorf("expiration = %v", saved[i].ExpiresAt)
		}
	}
	if saved[0].TokenHash == saved[1].TokenHash {
		t.Error("le token est réutilisé")
	}
	for _, key := range f.redis.Keys() {
		if strings.Contains(strings.ToLower(key), "exemple") || strings.Contains(key, requester.IP) {
			t.Errorf("adresse lisible dans Redis: %s", key)
		}
	}
}

// gomock échoue si une demande est enregistrée sans être attendue.
func TestEmailService_RequestRefused(t *testing.T) {
	ctx := context.Background()

	t.Run("adresse invalide", func(t *testing.T) {
		f := newEmailFixture(t)
		var validation *ValidationError
		if _, err := f.Request(ctx, requester, emailPayload("zoe", "faux")); !errors.As(err, &validation) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("mauvais mot de passe, puis essais épuisés", func(t *testing.T) {
		f := newEmailFixture(t)
		f.withPassword(t)
		// Le compteur est celui de la liaison Google.
		google := IdentityService{Users: UserService{UserRepo: f.users}, Redis: f.Redis}
		if err := google.UnlinkGoogle(ctx, 1, PasswordConfirmationPayload{"faux"}); !errors.Is(err, ErrWrongCurrentPassword) {
			t.Fatal(err)
		}
		for i := range 4 {
			if _, err := f.Request(ctx, requester, emailPayload(zoeEmail, "faux")); !errors.Is(err, ErrWrongCurrentPassword) {
				t.Errorf("essai %d: %v", i+2, err)
			}
		}
		if _, err := f.Request(ctx, requester, emailPayload(zoeEmail, "Password123!")); !errors.Is(err, ErrTooManyAttempts) {
			t.Errorf("ajout après 5 échecs: %v", err)
		}
		if err := f.Remove(ctx, 1, requester.SessionIssuedAt, PasswordConfirmationPayload{"Password123!"}); !errors.Is(err, ErrTooManyAttempts) {
			t.Errorf("retrait après 5 échecs: %v", err)
		}
		if len(f.sender.sent) != 0 {
			t.Errorf("envois = %v", f.sender.sent)
		}
	})
	t.Run("mot de passe changé depuis", func(t *testing.T) {
		f := newEmailFixture(t)
		f.withoutPassword()
		f.emails.EXPECT().SavePending(ctx, 1, gomock.Any(), gomock.Any()).Return(repository.ErrSessionOutdated)
		if _, err := f.Request(ctx, requester, f.confirmed(t, 1, zoeEmail)); !errors.Is(err, repository.ErrSessionOutdated) {
			t.Errorf("erreur = %v", err)
		}
		if len(f.sender.sent) != 0 {
			t.Error("email envoyé malgré le refus")
		}
	})
	t.Run("sans Redis", func(t *testing.T) {
		f := newEmailFixture(t)
		f.withoutPassword()
		payload := f.confirmed(t, 1, zoeEmail)
		f.redis.Close()
		if _, err := f.Request(ctx, requester, payload); !errors.Is(err, cache.ErrUnavailable) {
			t.Errorf("erreur = %v", err)
		}
	})
}

func TestEmailService_AccountWithoutPassword(t *testing.T) {
	f := newEmailFixture(t)
	f.withoutPassword()
	ctx := context.Background()
	f.emails.EXPECT().SavePending(ctx, 1, gomock.Any(), gomock.Any()).Return(nil)
	f.emails.EXPECT().Remove(ctx, 1, gomock.Any()).Return(model.EmailChange{UserID: 1}, nil)
	if response, err := f.Request(ctx, requester, f.confirmed(t, 1, zoeEmail)); err != nil || !response.Sent {
		t.Errorf("ajout: %+v, %v", response, err)
	}
	if err := f.Remove(ctx, 1, requester.SessionIssuedAt, noPassword); err != nil {
		t.Errorf("retrait: %v", err)
	}
}

func TestEmailService_Resend(t *testing.T) {
	ctx := context.Background()
	pendingEmail := zoeEmail

	t.Run("sans mot de passe demandé, avec un nouveau lien", func(t *testing.T) {
		f := newEmailFixture(t)
		f.withPassword(t)
		f.emails.EXPECT().GetStatus(ctx, 1).Return(model.EmailStatus{Pending: &pendingEmail}, nil)
		var renewed model.EmailConfirmation
		f.emails.EXPECT().RenewPending(ctx, 1, gomock.Any(), requester.SessionIssuedAt).
			DoAndReturn(func(_ context.Context, _ int, pending model.EmailConfirmation, _ time.Time) error {
				renewed = pending
				return nil
			})
		if response, err := f.Resend(ctx, requester); err != nil || !response.Sent {
			t.Fatalf("%+v, %v", response, err)
		}
		message := f.sender.sent[0]
		if message.To != zoeEmail || renewed.Email != zoeEmail || renewed.TokenHash != sha256Hex(tokenOf(t, message)) {
			t.Errorf("message %+v, demande %+v", message, renewed)
		}
	})
	t.Run("rien en attente", func(t *testing.T) {
		f := newEmailFixture(t)
		f.withPassword(t)
		f.emails.EXPECT().GetStatus(ctx, 1).Return(model.EmailStatus{Email: &pendingEmail}, nil)
		if _, err := f.Resend(ctx, requester); !errors.Is(err, repository.ErrNoPendingEmail) {
			t.Errorf("erreur = %v", err)
		}
	})
}

func TestEmailService_Limits(t *testing.T) {
	ctx := context.Background()
	account := func(id int, ip string) EmailRequester { return EmailRequester{UserID: id, IP: ip} }

	tests := map[string]struct {
		max    int
		window time.Duration
		// request décrit la i-ème demande : seul le critère testé se répète.
		request func(i int) (EmailRequester, string)
	}{
		"par compte": {5, time.Hour, func(i int) (EmailRequester, string) {
			return account(1, fmt.Sprintf("203.0.113.%d", i)), fmt.Sprintf("a%d@exemple.test", i)
		}},
		"par adresse IP": {20, time.Hour, func(i int) (EmailRequester, string) {
			return account(i+1, "203.0.113.1"), fmt.Sprintf("a%d@exemple.test", i)
		}},
		"par réseau IPv6 /64": {20, time.Hour, func(i int) (EmailRequester, string) {
			return account(i+1, fmt.Sprintf("2001:db8:1:2:%x::1", i)), fmt.Sprintf("a%d@exemple.test", i)
		}},
		"au total": {200, time.Hour, func(i int) (EmailRequester, string) {
			return account(i+1, fmt.Sprintf("203.0.113.%d", i)), fmt.Sprintf("a%d@exemple.test", i)
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newEmailFixture(t)
			f.anyAccountWithoutPassword()
			// Une demande refusée ne touche pas à la précédente : pas un appel de plus.
			f.emails.EXPECT().SavePending(ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(tt.max + 1)

			for i := range tt.max {
				by, email := tt.request(i)
				if _, err := f.Request(ctx, by, f.confirmed(t, by.UserID, email)); err != nil {
					t.Fatalf("demande %d: %v", i+1, err)
				}
			}
			by, email := tt.request(tt.max)
			if _, err := f.Request(ctx, by, f.confirmed(t, by.UserID, email)); !errors.Is(err, ErrTooManyEmails) {
				t.Errorf("au-delà de la limite: %v", err)
			}
			if len(f.sender.sent) != tt.max || len(f.sender.rehearsed) != 0 {
				t.Errorf("envois = %d, attendu %d ; simulés = %v", len(f.sender.sent), tt.max, f.sender.rehearsed)
			}
			f.redis.FastForward(tt.window + time.Second)
			if _, err := f.Request(ctx, by, f.confirmed(t, by.UserID, email)); err != nil {
				t.Errorf("après la fenêtre: %v", err)
			}
		})
	}

	t.Run("le renvoi compte aussi", func(t *testing.T) {
		f := newEmailFixture(t)
		f.withoutPassword()
		email := zoeEmail
		f.emails.EXPECT().GetStatus(ctx, 1).Return(model.EmailStatus{Pending: &email}, nil).Times(6)
		f.emails.EXPECT().RenewPending(ctx, 1, gomock.Any(), gomock.Any()).Return(nil).Times(5)
		for range 5 {
			if _, err := f.Resend(ctx, requester); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.Resend(ctx, requester); !errors.Is(err, ErrTooManyEmails) {
			t.Errorf("erreur = %v", err)
		}
	})
}

func TestEmailService_TotalLimitIsLoggedOnce(t *testing.T) {
	f := newEmailFixture(t)
	f.anyAccountWithoutPassword()
	f.redis.Set("email:sends:total:"+sha256Hex(""), "200")
	for i := range 3 {
		by := EmailRequester{UserID: i + 1, IP: fmt.Sprintf("203.0.113.%d", i)}
		if _, err := f.Request(context.Background(), by, f.confirmed(t, by.UserID, zoeEmail)); !errors.Is(err, ErrTooManyEmails) {
			t.Errorf("erreur = %v", err)
		}
	}
	if got := strings.Count(f.logs.String(), "limite totale"); got != 1 {
		t.Errorf("journal = %q", f.logs.String())
	}
}

// Rien ne doit distinguer cette réponse de celle d'un envoi : ni son contenu, ni sa durée,
// ni une panne du serveur d'envoi.
func TestEmailService_RecipientLimitIsSilent(t *testing.T) {
	ctx := context.Background()
	f := newEmailFixture(t)
	f.anyAccountWithoutPassword()
	// gomock échoue si la limite atteinte n'empêche pas de toucher à la demande précédente.
	f.emails.EXPECT().SavePending(ctx, gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).Times(11)
	request := func(i int, email string) EmailRequestResponse {
		t.Helper()
		response, err := f.Request(ctx, EmailRequester{UserID: i + 1, IP: fmt.Sprintf("203.0.113.%d", i)}, f.confirmed(t, i+1, email))
		if err != nil {
			t.Fatalf("demande %d: %v", i+1, err)
		}
		return response
	}

	for i := range 10 {
		if response := request(i, []string{"zoe@exemple.test", "ZOE+a@Exemple.test"}[i%2]); !response.Sent {
			t.Fatalf("demande %d non envoyée", i+1)
		}
	}
	if f.sender.sent[1].To != "ZOE+a@Exemple.test" {
		t.Errorf("destinataire modifié: %q", f.sender.sent[1].To)
	}

	if response := request(10, "Zoe+b@exemple.test"); !response.Sent {
		t.Error("la limite est visible")
	}
	if len(f.sender.sent) != 10 || !slices.Equal(f.sender.rehearsed, []string{"Zoe+b@exemple.test"}) {
		t.Errorf("envois = %d, simulés = %v", len(f.sender.sent), f.sender.rehearsed)
	}

	f.sender.err = mailer.ErrNotSent
	if response := request(11, zoeEmail); response.Sent {
		t.Error("une panne d'envoi révèle la limite")
	}
	f.sender.err = nil

	// Le renvoi suit la même règle, sans renouveler le lien.
	pending := zoeEmail
	f.emails.EXPECT().GetStatus(ctx, 13).Return(model.EmailStatus{Pending: &pending}, nil)
	if response, err := f.Resend(ctx, EmailRequester{UserID: 13, IP: "203.0.113.12"}); err != nil || !response.Sent {
		t.Errorf("renvoi: %+v, %v", response, err)
	}

	if len(f.pauses) != 13 {
		t.Fatalf("pauses = %v", f.pauses)
	}
	for i, d := range f.pauses {
		if d <= 0 || d > 2*time.Second {
			t.Errorf("pause %d = %v", i, d)
		}
	}

	f.redis.FastForward(24*time.Hour + time.Second)
	if response := request(13, zoeEmail); !response.Sent || len(f.sender.sent) != 11 {
		t.Errorf("après la période: %+v, %d envois", response, len(f.sender.sent))
	}
	f.assertLogsAreClean(t)
}

// Les autres limites passent avant : sinon un refus manquerait seulement pour cette adresse.
func TestEmailService_VisibleLimitsComeFirst(t *testing.T) {
	for _, limit := range []string{"account:" + sha256Hex("1"), "ip:" + sha256Hex(requester.IP), "total:" + sha256Hex("")} {
		f := newEmailFixture(t)
		f.withoutPassword()
		f.redis.Set("email:sends:"+limit, "200")
		f.redis.Set("email:sends:recipient:"+sha256Hex(strings.ToLower(zoeEmail)), "10")
		if _, err := f.Request(context.Background(), requester, f.confirmed(t, 1, zoeEmail)); !errors.Is(err, ErrTooManyEmails) {
			t.Errorf("%s: %v", limit, err)
		}
	}
}

func TestEmailService_PauseStopsWithRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() { (&EmailService{}).pause(ctx, time.Hour); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("l'attente continue après l'abandon de la requête")
	}
	started := time.Now()
	(&EmailService{}).pause(context.Background(), 20*time.Millisecond)
	if elapsed := time.Since(started); elapsed < 20*time.Millisecond {
		t.Errorf("attente de %v", elapsed)
	}
}

func TestEmailCountingKeys(t *testing.T) {
	for input, want := range map[string]string{
		"203.0.113.1": "203.0.113.1", "::ffff:203.0.113.1": "203.0.113.1",
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64", "2001:DB8:1:2::": "2001:db8:1:2::/64", "2001:db8:1:3::1": "2001:db8:1:3::/64",
		"fe80::1%eth0": "fe80::/64", "": "", "inconnue": "inconnue",
	} {
		if got := network(input); got != want {
			t.Errorf("network(%q) = %q, attendu %q", input, got, want)
		}
	}
	for input, want := range map[string]string{
		"Zoe@Exemple.test": "zoe@exemple.test", "zoe+a+b@exemple.test": "zoe@exemple.test", "zoe.d@exemple.test": "zoe.d@exemple.test",
		"Z.o.e+a@Gmail.com": "zoe@gmail.com", "zo.e@googlemail.com": "zoe@gmail.com", "zo.e@gmail.com.test": "zo.e@gmail.com.test",
		"+a@exemple.test": "+a@exemple.test",
	} {
		if got := mailbox(input); got != want {
			t.Errorf("mailbox(%q) = %q, attendu %q", input, got, want)
		}
	}
}

func TestEmailService_Confirm(t *testing.T) {
	ctx := context.Background()
	tests := map[string]struct {
		previous string
		warned   bool
	}{
		"premier email":          {"", false},
		"changement d'adresse":   {oldEmail, true},
		"même adresse confirmée": {strings.ToLower(zoeEmail), false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newEmailFixture(t)
			f.emails.EXPECT().Confirm(ctx, sha256Hex("TOKEN")).
				Return(model.EmailChange{UserID: 1, Username: "zoe", PreviousEmail: tt.previous, NewEmail: zoeEmail}, nil)
			if err := f.Confirm(ctx, ConfirmEmailPayload{"TOKEN"}); err != nil {
				t.Fatal(err)
			}
			if len(f.sender.sent) != 0 {
				t.Error("la confirmation attend l'envoi de l'avertissement")
			}
			f.runBackground()
			if !tt.warned {
				if len(f.sender.sent) != 0 {
					t.Errorf("envois = %+v", f.sender.sent)
				}
				return
			}
			if len(f.sender.sent) != 1 || f.sender.sent[0].To != oldEmail ||
				!strings.Contains(f.sender.sent[0].Body, "remplacée") || !strings.Contains(f.sender.sent[0].Body, "« zoe »") {
				t.Fatalf("envois = %+v", f.sender.sent)
			}
			if strings.Contains(f.sender.sent[0].Body, zoeEmail) {
				t.Error("l'avertissement révèle la nouvelle adresse")
			}
			if !strings.Contains(f.sender.sent[0].Body, "retirez-la si ce n'est pas la vôtre") {
				t.Error("l'avertissement ne demande pas de vérifier l'adresse du compte")
			}
		})
	}

	for _, want := range []error{repository.ErrInvalidEmailToken, repository.ErrEmailTaken} {
		t.Run(want.Error(), func(t *testing.T) {
			f := newEmailFixture(t)
			f.emails.EXPECT().Confirm(ctx, gomock.Any()).Return(model.EmailChange{}, want)
			if err := f.Confirm(ctx, ConfirmEmailPayload{"TOKEN"}); !errors.Is(err, want) {
				t.Errorf("erreur = %v", err)
			}
			f.runBackground()
			if len(f.sender.sent) != 0 {
				t.Errorf("envois = %+v", f.sender.sent)
			}
		})
	}
}

func TestEmailService_Remove(t *testing.T) {
	ctx := context.Background()

	t.Run("mauvais mot de passe", func(t *testing.T) {
		f := newEmailFixture(t)
		f.withPassword(t)
		if err := f.Remove(ctx, 1, requester.SessionIssuedAt, PasswordConfirmationPayload{"faux"}); !errors.Is(err, ErrWrongCurrentPassword) {
			t.Errorf("erreur = %v", err)
		}
	})
	for name, previous := range map[string]string{"adresse confirmée": oldEmail, "demande en attente seulement": ""} {
		t.Run(name, func(t *testing.T) {
			f := newEmailFixture(t)
			f.withPassword(t)
			f.emails.EXPECT().Remove(ctx, 1, requester.SessionIssuedAt).
				Return(model.EmailChange{UserID: 1, Username: "zoe", PreviousEmail: previous}, nil)
			if err := f.Remove(ctx, 1, requester.SessionIssuedAt, PasswordConfirmationPayload{"Password123!"}); err != nil {
				t.Fatal(err)
			}
			f.runBackground()
			if previous == "" {
				if len(f.sender.sent) != 0 {
					t.Errorf("envois = %+v", f.sender.sent)
				}
				return
			}
			if len(f.sender.sent) != 1 || f.sender.sent[0].To != oldEmail || !strings.Contains(f.sender.sent[0].Body, "retirée") {
				t.Errorf("envois = %+v", f.sender.sent)
			}
		})
	}
}

func TestEmailService_SendFailure(t *testing.T) {
	ctx := context.Background()
	f := newEmailFixture(t)
	f.withoutPassword()
	f.sender.err = fmt.Errorf("%w: connexion: délai dépassé", mailer.ErrNotSent)
	f.emails.EXPECT().SavePending(ctx, 1, gomock.Any(), gomock.Any()).Return(nil)
	f.emails.EXPECT().Confirm(ctx, gomock.Any()).Return(model.EmailChange{UserID: 1, Username: "zoe", PreviousEmail: oldEmail}, nil)

	response, err := f.Request(ctx, requester, f.confirmed(t, 1, zoeEmail))
	if err != nil || response.Sent {
		t.Errorf("%+v, %v", response, err)
	}
	if err := f.Confirm(ctx, ConfirmEmailPayload{"TOKEN"}); err != nil {
		t.Errorf("la confirmation dépend de l'avertissement: %v", err)
	}
	f.runBackground()

	logs := f.logs.String()
	if strings.Count(logs, "délai dépassé") != 2 {
		t.Errorf("journal = %q", logs)
	}
	f.assertLogsAreClean(t, tokenOf(t, f.sender.sent[0]))
}

func (f *emailFixture) assertLogsAreClean(t *testing.T, secrets ...string) {
	t.Helper()
	logs := strings.ToLower(f.logs.String())
	for _, secret := range append(secrets, "@", "TOKEN") {
		if strings.Contains(logs, strings.ToLower(secret)) {
			t.Errorf("le journal contient %q: %s", secret, logs)
		}
	}
}

func TestUserService_SignupWithEmail(t *testing.T) {
	ctx := context.Background()
	signup := func(f *emailFixture, email string) (*AuthResponse, error) {
		users := UserService{UserRepo: f.users, RefreshTokenRepo: f.sessions, JWTSecret: "secret", Email: f.EmailService}
		return users.Signup(ctx, AuthPayload{Username: "zoe", Password: "Password123!", Email: email, ClientIP: requester.IP})
	}
	accountCreated := func(f *emailFixture) {
		f.users.EXPECT().CreateUser(gomock.Any(), "zoe", gomock.Any()).Return(model.User{ID: 1, Username: "zoe"}, nil)
		f.sessions.EXPECT().CreateUserSession(ctx, 1, gomock.Any(), gomock.Any()).Return(nil)
	}
	// Une demande est toujours permise à un compte neuf, qui n'a jamais changé de mot de passe.
	savePending := func(f *emailFixture, err error) {
		f.emails.EXPECT().SavePending(gomock.Any(), 1, gomock.Cond(func(p model.EmailConfirmation) bool { return p.Email == zoeEmail }), gomock.Any()).Return(err)
	}

	t.Run("en attente sans attendre l'envoi", func(t *testing.T) {
		f := newEmailFixture(t)
		accountCreated(f)
		session, err := signup(f, " "+zoeEmail+" ")
		if err != nil || session.Token == "" {
			t.Fatalf("%+v, %v", session, err)
		}
		if len(f.sender.sent) != 0 || len(f.background) != 1 {
			t.Fatalf("envois pendant l'inscription = %d, en arrière-plan = %d", len(f.sender.sent), len(f.background))
		}
		savePending(f, nil) // après la réponse : sa durée ne dépend pas de l'adresse
		f.runBackground()
		if len(f.sender.sent) != 1 || f.sender.sent[0].To != zoeEmail || tokenOf(t, f.sender.sent[0]) == "" {
			t.Errorf("envois = %+v", f.sender.sent)
		}
	})
	t.Run("sans email", func(t *testing.T) {
		f := newEmailFixture(t)
		accountCreated(f)
		if _, err := signup(f, "  "); err != nil || len(f.background) != 0 {
			t.Errorf("erreur %v, envois %d", err, len(f.background))
		}
	})
	t.Run("format invalide", func(t *testing.T) {
		f := newEmailFixture(t) // gomock échoue si un compte est créé
		var validation *ValidationError
		if _, err := signup(f, "zoe@"); !errors.As(err, &validation) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("emails désactivés", func(t *testing.T) {
		f := newEmailFixture(t)
		accountCreated(f)
		f.EmailService = nil
		if _, err := signup(f, "zoe@"); err != nil {
			t.Errorf("erreur = %v", err)
		}
	})

	for name, breakIt := range map[string]func(f *emailFixture){
		"envoi impossible": func(f *emailFixture) {
			savePending(f, nil)
			f.sender.err = fmt.Errorf("%w: panne", mailer.ErrNotSent)
		},
		"demande non enregistrée": func(f *emailFixture) { savePending(f, errors.New("panne")) },
		"Redis en panne":          func(f *emailFixture) { f.redis.Close() },
		"limite atteinte": func(f *emailFixture) {
			f.redis.Set("email:sends:recipient:"+sha256Hex(strings.ToLower(zoeEmail)), "10")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newEmailFixture(t)
			accountCreated(f)
			breakIt(f)
			if session, err := signup(f, zoeEmail); err != nil || session == nil {
				t.Errorf("l'inscription échoue: %v", err)
			}
			f.runBackground()
			if f.logs.Len() == 0 {
				t.Error("échec non journalisé")
			}
			f.assertLogsAreClean(t)
		})
	}
}

// La requête d'inscription est terminée quand l'email part.
func TestEmailService_BackgroundSurvivesRequest(t *testing.T) {
	f := newEmailFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	received := make(chan error, 1)
	f.Sender = senderFunc(func(ctx context.Context) { received <- ctx.Err() })
	f.Background = nil
	cancel()
	f.inBackground(ctx, func(ctx context.Context) { f.send(ctx, 1, mailer.Message{}) })
	select {
	case err := <-received:
		if err != nil {
			t.Errorf("contexte annulé: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("aucun envoi")
	}
}

type senderFunc func(context.Context)

func (f senderFunc) Rehearse(context.Context, string) error { return nil }

func (f senderFunc) Send(ctx context.Context, _ mailer.Message) error {
	f(ctx)
	return nil
}

func TestEmailService_Status(t *testing.T) {
	f := newEmailFixture(t)
	f.emails.EXPECT().GetStatus(gomock.Any(), 1).Return(model.EmailStatus{}, pgx.ErrNoRows)
	if _, err := f.Status(context.Background(), 1); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("erreur = %v", err)
	}
}

func TestValidateEmail(t *testing.T) {
	valid := []string{"zoe@exemple.fr", "Zoe.D+setly@sous.exemple.test", "o'connor_1@ex-emple.fr"}
	invalid := []string{
		"", "zoe", "zoe@", "@exemple.fr", "zoe@exemple", "zoe@@exemple.fr", "a b@exemple.fr", "zoé@exemple.fr",
		"zoe@exemple.fr\r\nBcc: x@exemple.fr", "zoe@exemple.fr\n", "zoe@exemple.fr,x@exemple.fr", "Zoe <zoe@exemple.fr>",
		"<zoe@exemple.fr>", `"zoe"@exemple.fr`, ".zoe@exemple.fr", "zoe..d@exemple.fr", "zoe@-exemple.fr", "zoe@[127.0.0.1]",
		strings.Repeat("a", 65) + "@exemple.fr", "zoe@" + strings.Repeat("abcdefgh.", 30) + "fr",
	}
	for _, email := range slices.Concat(valid, invalid) {
		if err := ValidateEmail(email); (err == nil) != slices.Contains(valid, email) {
			t.Errorf("%q: %v", email, err)
		}
	}
}
