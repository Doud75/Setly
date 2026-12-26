package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/auth/oauth"
	"setlist/cache"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.uber.org/mock/gomock"
)

const googleSub = "google-sub-1"

var (
	zoeIdentity = model.ExternalIdentity{Provider: "google", ProviderUserID: googleSub, Email: "zoe@exemple.test"}
	noPassword  = PasswordConfirmationPayload{}
)

// fakeGoogle vérifie qu'on lui rend le nonce et le verifier du départ.
type fakeGoogle struct {
	identity  oauth.Identity
	err       error
	nonce     string
	verifier  string
	exchanges int
}

func (f *fakeGoogle) AuthCodeURL(_ context.Context, state, nonce, verifier string) (string, error) {
	f.nonce, f.verifier = nonce, verifier
	return "https://google.test/auth?state=" + state, f.err
}

func (f *fakeGoogle) Exchange(_ context.Context, code, nonce, verifier string) (oauth.Identity, error) {
	f.exchanges++
	if f.err != nil {
		return oauth.Identity{}, f.err
	}
	if code != "code" || nonce != f.nonce || verifier != f.verifier || nonce == "" || verifier == "" {
		return oauth.Identity{}, oauth.ErrInvalidIdentity
	}
	return f.identity, nil
}

type identityFixture struct {
	IdentityService
	google     *fakeGoogle
	redis      *miniredis.Miniredis
	users      *mocks.MockUserRepository
	sessions   *mocks.MockRefreshTokenRepository
	identities *mocks.MockUserIdentityRepository
}

func newIdentityFixture(t *testing.T) *identityFixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { client.Close() })

	f := &identityFixture{
		google:     &fakeGoogle{identity: oauth.Identity{Subject: googleSub, Name: "Zoé Dupont", Email: "zoe@exemple.test"}},
		redis:      mr,
		users:      mocks.NewMockUserRepository(ctrl),
		sessions:   mocks.NewMockRefreshTokenRepository(ctrl),
		identities: mocks.NewMockUserIdentityRepository(ctrl),
	}
	f.IdentityService = IdentityService{
		Users:      UserService{UserRepo: f.users, RefreshTokenRepo: f.sessions, JWTSecret: "testsecret", Redis: client},
		Identities: f.identities,
		Google:     f.google,
		Redis:      client,
	}
	return f
}

func (f *identityFixture) startLogin(t *testing.T) OAuthCallbackPayload {
	t.Helper()
	start, err := f.StartGoogleLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return OAuthCallbackPayload{Code: "code", State: start.State}
}

// startLink part d'un compte sans mot de passe.
func (f *identityFixture) startLink(t *testing.T, userID int) OAuthCallbackPayload {
	t.Helper()
	f.users.EXPECT().FindUserByID(gomock.Any(), userID).Return(model.User{ID: userID}, nil)
	start, err := f.StartGoogleLink(context.Background(), userID, noPassword)
	if err != nil {
		t.Fatal(err)
	}
	return OAuthCallbackPayload{Code: "code", State: start.State}
}

// startConfirmation part vers Google pour confirmer une action.
func (f *identityFixture) startConfirmation(t *testing.T, userID int, action ConfirmedAction) OAuthCallbackPayload {
	t.Helper()
	start, err := f.StartGoogleConfirmation(context.Background(), userID, StartGoogleConfirmationPayload{Action: action})
	if err != nil {
		t.Fatal(err)
	}
	return OAuthCallbackPayload{Code: "code", State: start.State}
}

// confirmation déroule le passage par Google et retourne son token.
func (f *identityFixture) confirmation(t *testing.T, userID int, action ConfirmedAction) string {
	t.Helper()
	f.identities.EXPECT().FindUserID(gomock.Any(), "google", googleSub).Return(userID, nil)
	response, err := f.ConfirmWithGoogle(context.Background(), userID, f.startConfirmation(t, userID, action))
	if err != nil {
		t.Fatal(err)
	}
	return response.Token
}

// signupToken déroule une première connexion jusqu'au choix du nom.
func (f *identityFixture) signupToken(t *testing.T) string {
	t.Helper()
	f.identities.EXPECT().FindUserID(gomock.Any(), "google", googleSub).Return(0, repository.ErrIdentityNotFound)
	session, signup, err := f.LoginWithGoogle(context.Background(), f.startLogin(t))
	if err != nil || session != nil || signup == nil {
		t.Fatalf("session %v, inscription %v, erreur %v", session, signup, err)
	}
	return signup.SignupToken
}

func TestIdentityService_LoginKnownIdentity(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	bands := []model.BandWithRole{{ID: 3, Name: "A"}, {ID: 7, Name: "B", IsDefault: true}}
	f.identities.EXPECT().FindUserID(ctx, "google", googleSub).Return(42, nil)
	f.users.EXPECT().FindBandsWithRoleByUserID(ctx, 42).Return(bands, nil)
	f.sessions.EXPECT().CreateUserSession(ctx, 42, gomock.Any(), expiresIn180Days()).Return(nil)

	session, signup, err := f.LoginWithGoogle(ctx, f.startLogin(t))
	if err != nil || signup != nil {
		t.Fatalf("inscription %v, erreur %v", signup, err)
	}
	if session.Token == "" || session.RefreshToken == "" || len(session.Bands) != 2 ||
		session.DefaultBandID == nil || *session.DefaultBandID != 7 {
		t.Errorf("session inattendue: %+v", session)
	}
}

func TestIdentityService_StateIsSingleUse(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()

	for name, state := range map[string]string{"absent": "", "inconnu": "inconnu"} {
		if _, _, err := f.LoginWithGoogle(ctx, OAuthCallbackPayload{Code: "code", State: state}); !errors.Is(err, ErrInvalidOAuthState) {
			t.Errorf("état %s: %v", name, err)
		}
	}

	expired := f.startLogin(t)
	f.redis.FastForward(10*time.Minute + time.Second)
	if _, _, err := f.LoginWithGoogle(ctx, expired); !errors.Is(err, ErrInvalidOAuthState) {
		t.Errorf("état expiré: %v", err)
	}
	if f.google.exchanges != 0 {
		t.Error("Google appelé malgré un état invalide")
	}

	// Un échec chez Google consomme quand même l'état.
	payload := f.startLogin(t)
	f.google.err = oauth.ErrInvalidIdentity
	if _, _, err := f.LoginWithGoogle(ctx, payload); !errors.Is(err, oauth.ErrInvalidIdentity) {
		t.Errorf("id_token incorrect: %v", err)
	}
	f.google.err = nil
	if _, _, err := f.LoginWithGoogle(ctx, payload); !errors.Is(err, ErrInvalidOAuthState) {
		t.Errorf("état réutilisé: %v", err)
	}
}

func TestIdentityService_StateModesAreNotInterchangeable(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()

	if _, _, err := f.LoginWithGoogle(ctx, f.startLink(t, 1)); !errors.Is(err, ErrInvalidOAuthState) {
		t.Errorf("état de liaison présenté à la connexion: %v", err)
	}
	if err := f.LinkGoogle(ctx, 1, linkIssuedAt, f.startLogin(t)); !errors.Is(err, ErrInvalidOAuthState) {
		t.Errorf("état de connexion présenté à la liaison: %v", err)
	}
	if f.google.exchanges != 0 {
		t.Error("Google appelé malgré un mauvais mode")
	}
}

func TestIdentityService_CompleteSignup(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	token := f.signupToken(t)

	for _, key := range f.redis.Keys() {
		value, _ := f.redis.Get(key)
		if strings.Contains(key+value, token) {
			t.Error("le signup_token est stocké en clair")
		}
	}

	var validation *ValidationError
	if _, err := f.CompleteGoogleSignup(ctx, CompleteSignupPayload{token, "a b"}); !errors.As(err, &validation) {
		t.Fatalf("nom invalide: %v", err)
	}

	f.identities.EXPECT().CreateUserWithIdentity(ctx, "pris", zoeIdentity).Return(model.User{}, repository.ErrDuplicateUsername)
	f.identities.EXPECT().FindUserID(ctx, "google", googleSub).Return(0, repository.ErrIdentityNotFound)
	if _, err := f.CompleteGoogleSignup(ctx, CompleteSignupPayload{token, "pris"}); !errors.Is(err, repository.ErrDuplicateUsername) {
		t.Fatalf("nom pris: %v", err)
	}

	f.identities.EXPECT().CreateUserWithIdentity(ctx, "zoe", zoeIdentity).Return(model.User{ID: 5}, nil)
	f.sessions.EXPECT().CreateUserSession(ctx, 5, gomock.Any(), expiresIn180Days()).Return(nil)
	session, err := f.CompleteGoogleSignup(ctx, CompleteSignupPayload{token, " zoe "})
	if err != nil || session.Token == "" || session.Bands == nil {
		t.Fatalf("session %+v, erreur %v", session, err)
	}

	if _, err := f.CompleteGoogleSignup(ctx, CompleteSignupPayload{token, "zoe2"}); !errors.Is(err, ErrInvalidSignupToken) {
		t.Errorf("token réutilisé: %v", err)
	}
}

func TestIdentityService_SignupTokenExpires(t *testing.T) {
	f := newIdentityFixture(t)
	token := f.signupToken(t)
	f.redis.FastForward(10*time.Minute + time.Second)
	if _, err := f.CompleteGoogleSignup(context.Background(), CompleteSignupPayload{token, "zoe"}); !errors.Is(err, ErrInvalidSignupToken) {
		t.Errorf("erreur = %v", err)
	}
}

// Les deux requêtes portent le même nom : la perdante doit apprendre que son
// compte existe, pas que « le nom est pris ».
func TestIdentityService_ConcurrentSignup(t *testing.T) {
	f := newIdentityFixture(t)
	ctx := context.Background()
	token := f.signupToken(t)

	var mu sync.Mutex
	created := 0
	bothArrived := make(chan struct{})
	f.identities.EXPECT().CreateUserWithIdentity(ctx, "zoe", zoeIdentity).Times(2).
		DoAndReturn(func(context.Context, string, model.ExternalIdentity) (model.User, error) {
			mu.Lock()
			created++
			first := created == 1
			mu.Unlock()
			if first {
				<-bothArrived
				return model.User{ID: 5}, nil
			}
			close(bothArrived)
			return model.User{}, repository.ErrDuplicateUsername
		})
	f.identities.EXPECT().FindUserID(ctx, "google", googleSub).Return(5, nil)
	f.sessions.EXPECT().CreateUserSession(ctx, 5, gomock.Any(), gomock.Any()).Return(nil)

	errs := make(chan error, 2)
	for range 2 {
		go func() {
			err := errors.New("arrêté par gomock")
			defer func() { errs <- err }() // gomock quitte la goroutine s'il échoue
			_, err = f.CompleteGoogleSignup(ctx, CompleteSignupPayload{token, "zoe"})
		}()
	}
	first, second := <-errs, <-errs
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, repository.ErrIdentityTaken) {
		t.Errorf("erreurs = %v / %v", first, second)
	}
}

// Date d'émission du JWT qui termine la liaison : elle doit parvenir au dépôt telle quelle.
var linkIssuedAt = time.Now().Add(-time.Minute)

func TestIdentityService_Link(t *testing.T) {
	ctx := context.Background()

	t.Run("identité libre", func(t *testing.T) {
		f := newIdentityFixture(t)
		f.identities.EXPECT().Link(ctx, 1, zoeIdentity, linkIssuedAt).Return(nil)
		if err := f.LinkGoogle(ctx, 1, linkIssuedAt, f.startLink(t, 1)); err != nil {
			t.Error(err)
		}
	})
	t.Run("autre compte au retour", func(t *testing.T) {
		f := newIdentityFixture(t)
		payload := f.startLink(t, 1)
		if err := f.LinkGoogle(ctx, 2, linkIssuedAt, payload); !errors.Is(err, ErrOAuthAccountMismatch) {
			t.Errorf("erreur = %v", err)
		}
		if err := f.LinkGoogle(ctx, 1, linkIssuedAt, payload); !errors.Is(err, ErrInvalidOAuthState) {
			t.Errorf("état réutilisable après un refus: %v", err)
		}
	})
	for _, want := range []error{repository.ErrIdentityTaken, repository.ErrProviderAlreadyLinked, repository.ErrSessionOutdated} {
		t.Run(want.Error(), func(t *testing.T) {
			f := newIdentityFixture(t)
			f.identities.EXPECT().Link(ctx, 1, zoeIdentity, linkIssuedAt).Return(want)
			if err := f.LinkGoogle(ctx, 1, linkIssuedAt, f.startLink(t, 1)); !errors.Is(err, want) {
				t.Errorf("erreur = %v", err)
			}
		})
	}
}

func TestIdentityService_Unavailable(t *testing.T) {
	ctx := context.Background()

	t.Run("Google", func(t *testing.T) {
		f := newIdentityFixture(t)
		payload := f.startLogin(t)
		f.google.err = fmt.Errorf("%w: panne", oauth.ErrUnavailable)
		if _, err := f.StartGoogleLogin(ctx); !errors.Is(err, oauth.ErrUnavailable) {
			t.Errorf("départ: %v", err)
		}
		if _, _, err := f.LoginWithGoogle(ctx, payload); !errors.Is(err, oauth.ErrUnavailable) {
			t.Errorf("retour: %v", err)
		}
	})

	check := func(t *testing.T, f *identityFixture, payload OAuthCallbackPayload) {
		if _, err := f.StartGoogleLogin(ctx); !errors.Is(err, cache.ErrUnavailable) {
			t.Errorf("départ: %v", err)
		}
		if _, _, err := f.LoginWithGoogle(ctx, payload); !errors.Is(err, cache.ErrUnavailable) {
			t.Errorf("retour: %v", err)
		}
		if err := f.LinkGoogle(ctx, 1, linkIssuedAt, payload); !errors.Is(err, cache.ErrUnavailable) {
			t.Errorf("liaison: %v", err)
		}
		if _, err := f.CompleteGoogleSignup(ctx, CompleteSignupPayload{"token", "zoe"}); !errors.Is(err, cache.ErrUnavailable) {
			t.Errorf("inscription: %v", err)
		}
	}
	t.Run("Redis injoignable", func(t *testing.T) {
		f := newIdentityFixture(t)
		payload := f.startLogin(t)
		f.redis.Close()
		check(t, f, payload)
	})
	t.Run("Redis absent", func(t *testing.T) {
		f := newIdentityFixture(t)
		payload := f.startLogin(t)
		f.Redis = nil
		check(t, f, payload)
	})
}

func TestIdentityService_ListLoginMethods(t *testing.T) {
	for hash, want := range map[string]bool{"": false, "hash": true} {
		f := newIdentityFixture(t)
		f.Google = nil // lisible même quand la fonctionnalité est désactivée
		ctx := context.Background()
		f.users.EXPECT().FindUserByID(ctx, 1).Return(model.User{ID: 1, PasswordHash: hash}, nil)
		f.identities.EXPECT().ListByUserID(ctx, 1).Return([]model.UserIdentity{{Provider: "google"}}, nil)
		methods, err := f.ListLoginMethods(ctx, 1)
		if err != nil || methods.HasPassword != want || len(methods.Identities) != 1 {
			t.Errorf("hash %q: %+v, %v", hash, methods, err)
		}
	}
}

func TestSuggestUsername(t *testing.T) {
	tests := map[string]string{
		"Zoé Dupont":                     "Zoe_Dupont",
		"Jean-François O'Connor":         "Jean_Francois_O_Connor",
		"  Åsa  Œrsted ":                 "Asa_OErsted",
		"":                               "musicien",
		"李":                              "musicien",
		"Al":                             "musicien",
		strings.Repeat("a", 49) + " bcd": strings.Repeat("a", 49),
	}
	for name, want := range tests {
		got := suggestUsername(name)
		if got != want {
			t.Errorf("suggestUsername(%q) = %q, attendu %q", name, got, want)
		}
		if err := ValidateUsername(got); err != nil {
			t.Errorf("suggestion %q refusée: %v", got, err)
		}
	}
}

func TestUserService_AccountWithoutPassword(t *testing.T) {
	ctx := context.Background()
	account := model.User{ID: 1, Username: "zoe"}

	t.Run("connexion refusée comme un mauvais mot de passe", func(t *testing.T) {
		f := newIdentityFixture(t)
		f.users.EXPECT().FindUserByUsername(ctx, "zoe").Return(account, nil).Times(2)
		for _, password := range []string{"", "Password123!"} {
			if _, err := f.Users.Login(ctx, LoginPayload{"zoe", password}); !errors.Is(err, ErrInvalidCredentials) {
				t.Errorf("mot de passe %q: %v", password, err)
			}
		}
	})
	t.Run("premier mot de passe sans l'actuel", func(t *testing.T) {
		f := newIdentityFixture(t)
		f.users.EXPECT().FindUserByID(ctx, 1).Return(account, nil)
		f.users.EXPECT().ChangePassword(ctx, gomock.Cond(func(c model.PasswordChange) bool {
			return c.UserID == 1 && c.CurrentHash == "" && c.NewHash != ""
		})).Return(false, nil)
		if _, err := f.Users.UpdatePassword(ctx, 1, UpdatePasswordPayload{NewPassword: "Password123!", GoogleConfirmation: f.confirmation(t, 1, ActionSetPassword)}); err != nil {
			t.Error(err)
		}
	})
	t.Run("mot de passe défini entre-temps", func(t *testing.T) {
		f := newIdentityFixture(t)
		f.users.EXPECT().FindUserByID(ctx, 1).Return(account, nil)
		f.users.EXPECT().ChangePassword(ctx, gomock.Any()).Return(false, repository.ErrPasswordChanged)
		if _, err := f.Users.UpdatePassword(ctx, 1, UpdatePasswordPayload{NewPassword: "Password123!", GoogleConfirmation: f.confirmation(t, 1, ActionSetPassword)}); !errors.Is(err, ErrWrongCurrentPassword) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("l'actuel reste obligatoire s'il existe", func(t *testing.T) {
		f := newIdentityFixture(t)
		hash, _ := hashPasswordForTest("Password123!")
		f.users.EXPECT().FindUserByID(ctx, 1).Return(model.User{ID: 1, PasswordHash: hash}, nil)
		if _, err := f.Users.UpdatePassword(ctx, 1, UpdatePasswordPayload{NewPassword: "NewPassword1!"}); !errors.Is(err, ErrWrongCurrentPassword) {
			t.Errorf("erreur = %v", err)
		}
	})
}

func TestIdentityService_PasswordConfirmation(t *testing.T) {
	ctx := context.Background()
	hash, err := hashPasswordForTest("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	right, wrong := PasswordConfirmationPayload{"Password123!"}, PasswordConfirmationPayload{"faux"}
	account := model.User{ID: 1, PasswordHash: hash}

	actions := map[string]func(*identityFixture, PasswordConfirmationPayload) error{
		"liaison": func(f *identityFixture, p PasswordConfirmationPayload) error {
			_, err := f.StartGoogleLink(ctx, 1, p)
			return err
		},
		"déliaison": func(f *identityFixture, p PasswordConfirmationPayload) error {
			return f.UnlinkGoogle(ctx, 1, p)
		},
	}
	for name, action := range actions {
		t.Run(name, func(t *testing.T) {
			newFixture := func(t *testing.T) *identityFixture {
				f := newIdentityFixture(t)
				f.users.EXPECT().FindUserByID(ctx, 1).Return(account, nil).AnyTimes()
				return f
			}

			// gomock échoue si Unlink est appelé sans être attendu.
			t.Run("mauvais ou absent", func(t *testing.T) {
				f := newFixture(t)
				for _, payload := range []PasswordConfirmationPayload{wrong, noPassword} {
					if err := action(f, payload); !errors.Is(err, ErrWrongCurrentPassword) {
						t.Errorf("erreur = %v", err)
					}
				}
				if f.google.nonce != "" {
					t.Error("départ vers Google malgré un mauvais mot de passe")
				}
			})

			t.Run("essais limités", func(t *testing.T) {
				f := newFixture(t)
				f.identities.EXPECT().Unlink(ctx, 1, "google").Return(nil).AnyTimes()
				for range 4 {
					action(f, wrong)
				}
				// Un succès remet le compteur à zéro.
				if err := action(f, right); err != nil {
					t.Fatalf("bon mot de passe: %v", err)
				}
				for i := range 5 {
					if err := action(f, wrong); !errors.Is(err, ErrWrongCurrentPassword) {
						t.Fatalf("essai %d: %v", i+1, err)
					}
				}
				// Même le bon mot de passe : une réponse différente le confirmerait.
				for _, payload := range []PasswordConfirmationPayload{wrong, right} {
					if err := action(f, payload); !errors.Is(err, ErrTooManyAttempts) {
						t.Errorf("après 5 échecs: %v", err)
					}
				}
				f.redis.FastForward(15*time.Minute + time.Second)
				if err := action(f, right); err != nil {
					t.Errorf("après la fenêtre: %v", err)
				}
			})

			t.Run("sans Redis", func(t *testing.T) {
				f := newFixture(t)
				f.redis.Close()
				if err := action(f, wrong); !errors.Is(err, cache.ErrUnavailable) {
					t.Errorf("erreur = %v", err)
				}
			})
		})
	}

	t.Run("compte sans mot de passe", func(t *testing.T) {
		f := newIdentityFixture(t)
		f.users.EXPECT().FindUserByID(ctx, 1).Return(model.User{ID: 1}, nil).Times(2)
		if _, err := f.StartGoogleLink(ctx, 1, noPassword); err != nil {
			t.Errorf("liaison: %v", err)
		}
		f.identities.EXPECT().Unlink(ctx, 1, "google").Return(repository.ErrLastLoginMethod)
		if err := f.UnlinkGoogle(ctx, 1, noPassword); !errors.Is(err, repository.ErrLastLoginMethod) {
			t.Errorf("déliaison: %v", err)
		}
	})
}

func TestIdentityService_ConfirmWithGoogle(t *testing.T) {
	ctx := context.Background()

	t.Run("action inconnue", func(t *testing.T) {
		f := newIdentityFixture(t)
		var invalid *ValidationError
		if _, err := f.StartGoogleConfirmation(ctx, 1, StartGoogleConfirmationPayload{Action: "autre"}); !errors.As(err, &invalid) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("autre compte Google", func(t *testing.T) {
		for name, found := range map[string]struct {
			owner int
			err   error
		}{"lié à un autre compte": {2, nil}, "inconnu": {0, repository.ErrIdentityNotFound}} {
			f := newIdentityFixture(t)
			f.identities.EXPECT().FindUserID(ctx, "google", googleSub).Return(found.owner, found.err)
			if _, err := f.ConfirmWithGoogle(ctx, 1, f.startConfirmation(t, 1, ActionSetPassword)); !errors.Is(err, ErrOtherGoogleAccount) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
	t.Run("demandée par un autre compte Setly", func(t *testing.T) {
		f := newIdentityFixture(t)
		if _, err := f.ConfirmWithGoogle(ctx, 2, f.startConfirmation(t, 1, ActionSetPassword)); !errors.Is(err, ErrOAuthAccountMismatch) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("retour d'un autre passage par Google", func(t *testing.T) {
		f := newIdentityFixture(t)
		for name, payload := range map[string]OAuthCallbackPayload{"connexion": f.startLogin(t), "liaison": f.startLink(t, 1)} {
			if _, err := f.ConfirmWithGoogle(ctx, 1, payload); !errors.Is(err, ErrInvalidOAuthState) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if err := f.LinkGoogle(ctx, 1, linkIssuedAt, f.startConfirmation(t, 1, ActionSetPassword)); !errors.Is(err, ErrInvalidOAuthState) {
			t.Errorf("confirmation utilisée pour lier: %v", err)
		}
	})
}

func TestConfirmAccount(t *testing.T) {
	ctx := context.Background()
	newFixture := func(t *testing.T) (*identityFixture, func(int, ConfirmedAction, string) error) {
		f := newIdentityFixture(t)
		for _, id := range []int{1, 2} {
			f.users.EXPECT().FindUserByID(ctx, id).Return(model.User{ID: id}, nil).AnyTimes()
		}
		return f, func(userID int, action ConfirmedAction, token string) error {
			_, err := confirmAccount(ctx, f.users, f.Redis, userID, action, AccountConfirmationPayload{GoogleConfirmation: token})
			return err
		}
	}

	t.Run("une seule fois", func(t *testing.T) {
		f, confirm := newFixture(t)
		token := f.confirmation(t, 1, ActionAddPasskey)
		if err := confirm(1, ActionAddPasskey, token); err != nil {
			t.Fatal(err)
		}
		if err := confirm(1, ActionAddPasskey, token); !errors.Is(err, ErrGoogleConfirmationRequired) {
			t.Errorf("rejouée: %v", err)
		}
	})
	t.Run("absente, inventée ou expirée", func(t *testing.T) {
		f, confirm := newFixture(t)
		token := f.confirmation(t, 1, ActionSetPassword)
		f.redis.FastForward(10*time.Minute + time.Second)
		for _, value := range []string{"", "inventée", token} {
			if err := confirm(1, ActionSetPassword, value); !errors.Is(err, ErrGoogleConfirmationRequired) {
				t.Errorf("%q: %v", value, err)
			}
		}
	})
	t.Run("autre compte ou autre action", func(t *testing.T) {
		f, confirm := newFixture(t)
		if err := confirm(2, ActionSetPassword, f.confirmation(t, 1, ActionSetPassword)); !errors.Is(err, ErrGoogleConfirmationRequired) {
			t.Errorf("autre compte: %v", err)
		}
		if err := confirm(1, ActionSetPassword, f.confirmation(t, 1, ActionChangeEmail)); !errors.Is(err, ErrGoogleConfirmationRequired) {
			t.Errorf("autre action: %v", err)
		}
	})
	t.Run("sans Redis", func(t *testing.T) {
		f, confirm := newFixture(t)
		token := f.confirmation(t, 1, ActionSetPassword)
		f.redis.Close()
		if err := confirm(1, ActionSetPassword, token); !errors.Is(err, cache.ErrUnavailable) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("ne remplace pas le mot de passe d'un compte qui en a un", func(t *testing.T) {
		f := newIdentityFixture(t)
		hash, _ := hashPasswordForTest("Password123!")
		f.users.EXPECT().FindUserByID(ctx, 1).Return(model.User{ID: 1, PasswordHash: hash}, nil)
		_, err := confirmAccount(ctx, f.users, f.Redis, 1, ActionSetPassword, AccountConfirmationPayload{GoogleConfirmation: f.confirmation(t, 1, ActionSetPassword)})
		if !errors.Is(err, ErrWrongCurrentPassword) {
			t.Errorf("erreur = %v", err)
		}
	})
}

// gomock échoue si le mot de passe, une passkey ou un email est enregistré malgré le refus.
func TestAccountWithoutPassword_NeedsGoogleConfirmation(t *testing.T) {
	ctx := context.Background()
	f := newIdentityFixture(t)
	f.users.EXPECT().FindUserByID(ctx, 1).Return(model.User{ID: 1}, nil).AnyTimes()
	passkeys := &PasskeyService{Users: f.Users, Redis: f.Redis}
	emails := &EmailService{Users: f.users, Redis: f.Redis}

	for name, try := range map[string]func() error{
		"mot de passe": func() error {
			_, err := f.Users.UpdatePassword(ctx, 1, UpdatePasswordPayload{NewPassword: "Password123!"})
			return err
		},
		"passkey": func() error {
			_, err := passkeys.BeginRegistration(ctx, 1, BeginPasskeyPayload{})
			return err
		},
		"email": func() error {
			_, err := emails.Request(ctx, EmailRequester{UserID: 1}, EmailPayload{Email: "zoe@exemple.test"})
			return err
		},
	} {
		if err := try(); !errors.Is(err, ErrGoogleConfirmationRequired) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Un nouveau mot de passe refusé ne consomme pas la confirmation.
	token := f.confirmation(t, 1, ActionSetPassword)
	var invalid *ValidationError
	if _, err := f.Users.UpdatePassword(ctx, 1, UpdatePasswordPayload{NewPassword: "court", GoogleConfirmation: token}); !errors.As(err, &invalid) {
		t.Errorf("mot de passe trop court: %v", err)
	}
	f.users.EXPECT().ChangePassword(ctx, gomock.Any()).Return(false, nil)
	if _, err := f.Users.UpdatePassword(ctx, 1, UpdatePasswordPayload{NewPassword: "Password123!", GoogleConfirmation: token}); err != nil {
		t.Errorf("après correction: %v", err)
	}
}
