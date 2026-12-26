package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/auth"
	"setlist/cache"
	"setlist/internal/passkeytest"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.uber.org/mock/gomock"
)

const (
	rpID     = "setly.test"
	rpOrigin = "https://setly.test"
)

// memoryPasskeys garde les passkeys en mémoire, avec les règles du dépôt PostgreSQL. Celles
// qui dépendent des verrous sont couvertes par les tests d'intégration.
type memoryPasskeys struct {
	handles  map[int][]byte
	owners   map[int]int // passkey → compte
	passkeys []model.Passkey
	err      error
	// beforeRecord s'exécute entre la vérification d'une connexion et son enregistrement.
	beforeRecord func()
}

func (m *memoryPasskeys) EnsureUserHandle(_ context.Context, userID int, candidate []byte) ([]byte, error) {
	if m.handles[userID] == nil {
		m.handles[userID] = candidate
	}
	return m.handles[userID], m.err
}

func (m *memoryPasskeys) ListByUserID(_ context.Context, userID int) ([]model.Passkey, error) {
	list := []model.Passkey{}
	for _, passkey := range m.passkeys {
		if m.owners[passkey.ID] == userID {
			list = append(list, passkey)
		}
	}
	return list, m.err
}

func (m *memoryPasskeys) FindOwner(_ context.Context, credentialID []byte) (model.PasskeyOwner, error) {
	if m.err != nil {
		return model.PasskeyOwner{}, m.err
	}
	for _, passkey := range m.passkeys {
		if bytes.Equal(passkey.Credential.ID, credentialID) {
			userID := m.owners[passkey.ID]
			return model.PasskeyOwner{UserID: userID, UserHandle: m.handles[userID], Passkey: passkey}, nil
		}
	}
	return model.PasskeyOwner{}, repository.ErrPasskeyNotFound
}

func (m *memoryPasskeys) Create(ctx context.Context, userID int, passkey model.Passkey, limit int, _ time.Time) (model.Passkey, error) {
	if m.err != nil {
		return model.Passkey{}, m.err
	}
	if list, _ := m.ListByUserID(ctx, userID); len(list) >= limit {
		return model.Passkey{}, repository.ErrTooManyPasskeys
	}
	if _, err := m.FindOwner(ctx, passkey.Credential.ID); err == nil {
		return model.Passkey{}, repository.ErrPasskeyTaken
	}
	passkey.ID, passkey.CreatedAt = len(m.owners)+1, time.Now()
	m.owners[passkey.ID] = userID
	m.passkeys = append(m.passkeys, passkey)
	return passkey, nil
}

func (m *memoryPasskeys) RecordUse(_ context.Context, passkeyID int, signCount uint32, backupState bool) error {
	if m.beforeRecord != nil {
		m.beforeRecord()
	}
	for i := range m.passkeys {
		if c := &m.passkeys[i].Credential; m.passkeys[i].ID == passkeyID {
			if signCount <= c.SignCount && (signCount != 0 || c.SignCount != 0) {
				return repository.ErrPasskeyCounter
			}
			now := time.Now()
			c.SignCount, c.BackupState, m.passkeys[i].LastUsedAt = signCount, backupState, &now
			return nil
		}
	}
	return repository.ErrPasskeyNotFound
}

func (m *memoryPasskeys) Rename(_ context.Context, userID, passkeyID int, name string) error {
	for i := range m.passkeys {
		if m.passkeys[i].ID == passkeyID && m.owners[passkeyID] == userID {
			m.passkeys[i].Name = name
			return nil
		}
	}
	return repository.ErrPasskeyNotFound
}

func (m *memoryPasskeys) Delete(_ context.Context, userID, passkeyID int, _ bool, _ time.Time) error {
	if m.owners[passkeyID] != userID {
		return repository.ErrPasskeyNotFound
	}
	m.passkeys = slices.DeleteFunc(m.passkeys, func(p model.Passkey) bool { return p.ID == passkeyID })
	return nil
}

type passkeyFixture struct {
	*PasskeyService
	redis    *miniredis.Miniredis
	users    *mocks.MockUserRepository
	sessions *mocks.MockRefreshTokenRepository
	store    *memoryPasskeys
}

func newPasskeyFixture(t *testing.T) *passkeyFixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { client.Close() })
	relyingParty, err := NewRelyingParty(rpID, rpOrigin, "Setly")
	if err != nil {
		t.Fatal(err)
	}
	f := &passkeyFixture{
		redis: mr, users: mocks.NewMockUserRepository(ctrl), sessions: mocks.NewMockRefreshTokenRepository(ctrl),
		store: &memoryPasskeys{handles: map[int][]byte{}, owners: map[int]int{}},
	}
	f.PasskeyService = &PasskeyService{
		Users:        UserService{UserRepo: f.users, RefreshTokenRepo: f.sessions, JWTSecret: "testsecret", Redis: client},
		Passkeys:     f.store,
		RelyingParty: relyingParty,
		Redis:        client,
	}
	return f
}

// confirmed remplace le passage par Google d'un compte sans mot de passe.
func (f *passkeyFixture) confirmed(t *testing.T, userID int, name string) BeginPasskeyPayload {
	t.Helper()
	token, err := storeGoogleConfirmation(context.Background(), f.Redis, googleConfirmation{UserID: userID, Action: ActionAddPasskey})
	if err != nil {
		t.Fatal(err)
	}
	return BeginPasskeyPayload{Name: name, AccountConfirmationPayload: AccountConfirmationPayload{GoogleConfirmation: token}}
}

// account déclare un compte sans mot de passe.
func (f *passkeyFixture) account(id int) {
	f.users.EXPECT().FindUserByID(gomock.Any(), id).Return(model.User{ID: id, Username: fmt.Sprintf("compte%d", id)}, nil).AnyTimes()
}

func (f *passkeyFixture) begin(t *testing.T, userID int, name string) *PasskeyRequest {
	t.Helper()
	request, err := f.BeginRegistration(context.Background(), userID, f.confirmed(t, userID, name))
	if err != nil {
		t.Fatal(err)
	}
	return request
}

// register ajoute une passkey au compte et retourne son appareil.
func (f *passkeyFixture) register(t *testing.T, userID int, prepare ...func(*passkeytest.Authenticator)) *passkeytest.Authenticator {
	t.Helper()
	f.account(userID)
	device := passkeytest.New(t, rpOrigin)
	for _, p := range prepare {
		p(device)
	}
	request := f.begin(t, userID, "")
	payload := PasskeyResponsePayload{Token: request.Token, Credential: device.Create(request.Options)}
	if _, err := f.FinishRegistration(context.Background(), userID, time.Now(), payload); err != nil {
		t.Fatalf("ajout: %v", err)
	}
	return device
}

func (f *passkeyFixture) login(t *testing.T, device *passkeytest.Authenticator) (*AuthResponse, error) {
	t.Helper()
	request, err := f.BeginLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return f.FinishLogin(context.Background(), PasskeyResponsePayload{Token: request.Token, Credential: device.Get(request.Options)})
}

// expectSession attend l'ouverture d'exactement n sessions pour le compte.
func (f *passkeyFixture) expectSession(userID, n int, bands ...model.BandWithRole) {
	f.users.EXPECT().FindBandsWithRoleByUserID(gomock.Any(), userID).Return(bands, nil).Times(n)
	f.sessions.EXPECT().CreateUserSession(gomock.Any(), userID, gomock.Any(), expiresIn180Days()).Return(nil).Times(n)
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &logs
}

func TestPasskeyService_AddThenLoginWithoutUsername(t *testing.T) {
	f := newPasskeyFixture(t)
	ctx := context.Background()
	f.account(42)
	device := passkeytest.New(t, rpOrigin)
	device.Transports = []string{"hybrid", "inconnu", "internal"}

	begin := f.begin(t, 42, "  iPhone de Léa  ")
	options := passkeytest.Parse(t, begin.Options)
	selection := options.AuthenticatorSelection
	if selection.ResidentKey != "required" || !selection.RequireResidentKey || selection.UserVerification != "required" {
		t.Errorf("exigences de l'ajout = %+v", selection)
	}
	if options.RP.ID != rpID || options.RP.Name != "Setly" || options.User.Name != "compte42" || len(options.ExcludeCredentials) != 0 {
		t.Errorf("demande d'ajout = %+v", options)
	}
	if ttl := f.redis.TTL(passkeyChallengeKey(begin.Token)); ttl != 5*time.Minute {
		t.Errorf("durée du challenge = %v", ttl)
	}

	added, err := f.FinishRegistration(ctx, 42, time.Now(), PasskeyResponsePayload{begin.Token, device.Create(begin.Options)})
	if err != nil || added.Name != "iPhone de Léa" {
		t.Fatalf("ajout = %+v, %v", added, err)
	}
	if list, err := f.List(ctx, 42); err != nil || len(list) != 1 || !slices.Equal(list[0].Credential.Transports, []string{"hybrid", "internal"}) {
		t.Errorf("liste = %+v, %v", list, err)
	}

	request, err := f.BeginLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	options = passkeytest.Parse(t, request.Options)
	if options.RPID != rpID || options.UserVerification != "required" || len(options.AllowCredentials) != 0 {
		t.Errorf("demande de connexion = %+v", options)
	}
	f.expectSession(42, 1, model.BandWithRole{ID: 3}, model.BandWithRole{ID: 7, IsDefault: true})
	device.SignCount = 2
	session, err := f.FinishLogin(ctx, PasskeyResponsePayload{request.Token, device.Get(request.Options)})
	if err != nil {
		t.Fatalf("connexion: %v", err)
	}
	if session.Token == "" || session.RefreshToken == "" || len(session.Bands) != 2 || session.DefaultBandID == nil || *session.DefaultBandID != 7 {
		t.Errorf("session = %+v", session)
	}
	if used := f.store.passkeys[0]; used.LastUsedAt == nil || used.Credential.SignCount != 2 {
		t.Errorf("utilisation non enregistrée: %+v", used)
	}
}

func TestPasskeyService_UserHandleIsRandomAndStable(t *testing.T) {
	f := newPasskeyFixture(t)
	first := f.register(t, 1)
	second := f.register(t, 1)
	other := f.register(t, 2)
	if len(first.UserHandle) != 64 || !bytes.Equal(first.UserHandle, second.UserHandle) || bytes.Equal(first.UserHandle, other.UserHandle) {
		t.Errorf("identifiants = %x, %x, %x", first.UserHandle, second.UserHandle, other.UserHandle)
	}

	// L'appareil qui a déjà une passkey de ce compte la reconnaît.
	options := passkeytest.Parse(t, f.begin(t, 1, "").Options)
	if len(options.ExcludeCredentials) != 2 || options.ExcludeCredentials[0].ID != base64.RawURLEncoding.EncodeToString(first.CredentialID) {
		t.Errorf("passkeys exclues = %+v", options.ExcludeCredentials)
	}
}

func TestPasskeyService_WrongPasswordCreatesNoChallenge(t *testing.T) {
	f := newPasskeyFixture(t)
	hash, err := auth.HashPassword("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	f.users.EXPECT().FindUserByID(gomock.Any(), 1).Return(model.User{ID: 1, PasswordHash: hash}, nil).AnyTimes()
	wrong := PasswordConfirmationPayload{CurrentPassword: "faux"}
	// Le même compteur pour l'ajout et la suppression.
	for i := range 5 {
		if i%2 == 0 {
			_, err = f.BeginRegistration(context.Background(), 1, BeginPasskeyPayload{AccountConfirmationPayload: AccountConfirmationPayload{PasswordConfirmationPayload: wrong}})
		} else {
			err = f.Delete(context.Background(), 1, 1, time.Now(), wrong)
		}
		if !errors.Is(err, ErrWrongCurrentPassword) {
			t.Fatalf("essai %d: %v", i+1, err)
		}
	}
	right := BeginPasskeyPayload{AccountConfirmationPayload: AccountConfirmationPayload{PasswordConfirmationPayload: PasswordConfirmationPayload{CurrentPassword: "Password123!"}}}
	if _, err := f.BeginRegistration(context.Background(), 1, right); !errors.Is(err, ErrTooManyAttempts) {
		t.Errorf("après 5 essais: %v", err)
	}
	if keys := f.redis.Keys(); !slices.Equal(keys, []string{"identity:password-attempts:1"}) {
		t.Errorf("clés Redis = %v", keys)
	}

	f.redis.FlushAll()
	if _, err := f.BeginRegistration(context.Background(), 1, right); err != nil {
		t.Errorf("bon mot de passe: %v", err)
	}
}

// Chaque réponse est correctement signée, sauf sur le point nommé.
var refusedResponses = map[string]func(*passkeytest.Authenticator){
	"origine étrangère":         func(a *passkeytest.Authenticator) { a.Origin = "https://setly.evil.test" },
	"origine d'un sous-domaine": func(a *passkeytest.Authenticator) { a.Origin = "https://blog.setly.test" },
	"origine sans https":        func(a *passkeytest.Authenticator) { a.Origin = "http://setly.test" },
	"RP ID étranger":            func(a *passkeytest.Authenticator) { a.RPID = "evil.test" },
	"dans un cadre d'un autre site": func(a *passkeytest.Authenticator) {
		a.CrossOrigin = true
	},
	"utilisateur non vérifié": func(a *passkeytest.Authenticator) { a.Flags &^= passkeytest.UserVerified },
	"utilisateur absent":      func(a *passkeytest.Authenticator) { a.Flags &^= passkeytest.UserPresent },
	"sauvegardée sans pouvoir l'être": func(a *passkeytest.Authenticator) {
		a.Flags |= passkeytest.BackupState
	},
	"autre opération": func(a *passkeytest.Authenticator) { a.CeremonyType = "payment.get" },
}

func TestPasskeyService_RefusesInvalidRegistration(t *testing.T) {
	for name, breakIt := range refusedResponses {
		t.Run(name, func(t *testing.T) {
			f := newPasskeyFixture(t)
			logs := captureLogs(t)
			f.account(1)
			request := f.begin(t, 1, "")
			device := passkeytest.New(t, rpOrigin)
			valid := device.Create(request.Options)
			breakIt(device)
			_, err := f.FinishRegistration(context.Background(), 1, time.Now(), PasskeyResponsePayload{request.Token, device.Create(request.Options)})
			if !errors.Is(err, ErrPasskeyRefused) || len(f.store.passkeys) != 0 {
				t.Errorf("erreur %v, passkeys %d", err, len(f.store.passkeys))
			}
			assertNoSecret(t, logs, request, device)
			// Le challenge est consommé avant la vérification.
			if _, err := f.FinishRegistration(context.Background(), 1, time.Now(), PasskeyResponsePayload{request.Token, valid}); !errors.Is(err, ErrInvalidPasskeyChallenge) {
				t.Errorf("seconde réponse: %v", err)
			}
		})
	}
}

func TestPasskeyService_RefusesInvalidLogin(t *testing.T) {
	cases := map[string]func(*passkeytest.Authenticator){
		"identifiant d'un autre compte": func(a *passkeytest.Authenticator) { a.UserHandle = bytes.Repeat([]byte{7}, 64) },
		"sans identifiant de compte":    func(a *passkeytest.Authenticator) { a.UserHandle = nil },
		"passkey inconnue":              func(a *passkeytest.Authenticator) { a.CredentialID = []byte("inconnue") },
		"clé d'un autre appareil": func(a *passkeytest.Authenticator) {
			other := passkeytest.New(t, rpOrigin)
			other.CredentialID, other.UserHandle, other.SignCount = a.CredentialID, a.UserHandle, a.SignCount
			*a = *other
		},
		"devenue synchronisable": func(a *passkeytest.Authenticator) { a.Flags |= passkeytest.BackupEligible },
	}
	for name, breakIt := range refusedResponses {
		cases[name] = breakIt
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			f := newPasskeyFixture(t)
			device := f.register(t, 1)
			device.SignCount++
			logs := captureLogs(t)
			request, err := f.BeginLogin(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			valid := device.Get(request.Options)
			breakIt(device)
			// Aucune session n'est attendue : les mocks refuseraient l'appel.
			session, err := f.FinishLogin(context.Background(), PasskeyResponsePayload{request.Token, device.Get(request.Options)})
			if session != nil || !errors.Is(err, ErrPasskeyLoginFailed) || f.store.passkeys[0].LastUsedAt != nil {
				t.Errorf("session %v, erreur %v", session, err)
			}
			assertNoSecret(t, logs, request, device)
			if _, err := f.FinishLogin(context.Background(), PasskeyResponsePayload{request.Token, valid}); !errors.Is(err, ErrPasskeyLoginFailed) {
				t.Errorf("seconde réponse: %v", err)
			}
		})
	}
}

func assertNoSecret(t *testing.T, logs *bytes.Buffer, request *PasskeyRequest, device *passkeytest.Authenticator) {
	t.Helper()
	for name, secret := range map[string]string{
		"token": request.Token, "challenge": passkeytest.Parse(t, request.Options).Challenge,
		"credential_id":                base64.RawURLEncoding.EncodeToString(device.CredentialID),
		"credential_id en hexadécimal": fmt.Sprintf("%x", device.CredentialID),
		"identifiant du compte":        base64.RawURLEncoding.EncodeToString(device.UserHandle),
	} {
		if secret != "" && strings.Contains(logs.String(), secret) {
			t.Errorf("journal: %s présent dans %q", name, logs)
		}
	}
	if logs.Len() == 0 {
		t.Error("le refus ne laisse aucune trace")
	}
}

func TestPasskeyService_ChallengeIsSingleUseAndBoundToItsPurpose(t *testing.T) {
	f := newPasskeyFixture(t)
	ctx := context.Background()
	device := f.register(t, 1)
	f.account(2)

	t.Run("connexion rejouée", func(t *testing.T) {
		request, _ := f.BeginLogin(ctx)
		device.SignCount++
		payload := PasskeyResponsePayload{request.Token, device.Get(request.Options)}
		f.expectSession(1, 1)
		if _, err := f.FinishLogin(ctx, payload); err != nil {
			t.Fatal(err)
		}
		if _, err := f.FinishLogin(ctx, payload); !errors.Is(err, ErrPasskeyLoginFailed) {
			t.Errorf("rejouée: %v", err)
		}
	})
	t.Run("connexion expirée", func(t *testing.T) {
		request, _ := f.BeginLogin(ctx)
		f.redis.FastForward(5 * time.Minute)
		if _, err := f.FinishLogin(ctx, PasskeyResponsePayload{request.Token, device.Get(request.Options)}); !errors.Is(err, ErrPasskeyLoginFailed) {
			t.Errorf("expirée: %v", err)
		}
	})
	t.Run("ajout expiré", func(t *testing.T) {
		request := f.begin(t, 1, "")
		f.redis.FastForward(5 * time.Minute)
		if _, err := f.FinishRegistration(ctx, 1, time.Now(), PasskeyResponsePayload{request.Token, passkeytest.New(t, rpOrigin).Create(request.Options)}); !errors.Is(err, ErrInvalidPasskeyChallenge) {
			t.Errorf("expiré: %v", err)
		}
	})
	t.Run("challenge d'ajout pour une connexion", func(t *testing.T) {
		request := f.begin(t, 1, "")
		options := passkeytest.Parse(t, request.Options)
		device.SignCount++
		assertion := device.Get(map[string]any{"challenge": options.Challenge, "rpId": options.RP.ID})
		if _, err := f.FinishLogin(ctx, PasskeyResponsePayload{request.Token, assertion}); !errors.Is(err, ErrPasskeyLoginFailed) {
			t.Errorf("connexion: %v", err)
		}
	})
	t.Run("challenge de connexion pour un ajout", func(t *testing.T) {
		request, _ := f.BeginLogin(ctx)
		options := passkeytest.Parse(t, request.Options)
		creation := passkeytest.New(t, rpOrigin).Create(map[string]any{"challenge": options.Challenge, "rp": map[string]string{"id": rpID}})
		if _, err := f.FinishRegistration(ctx, 1, time.Now(), PasskeyResponsePayload{request.Token, creation}); !errors.Is(err, ErrInvalidPasskeyChallenge) {
			t.Errorf("ajout: %v", err)
		}
	})
	t.Run("challenge d'une autre demande", func(t *testing.T) {
		mine, _ := f.BeginLogin(ctx)
		other, _ := f.BeginLogin(ctx)
		device.SignCount++
		logs := captureLogs(t)
		if _, err := f.FinishLogin(ctx, PasskeyResponsePayload{mine.Token, device.Get(other.Options)}); !errors.Is(err, ErrPasskeyLoginFailed) {
			t.Errorf("connexion: %v", err)
		}
		// La bibliothèque met les deux challenges dans le détail de cette erreur.
		assertNoSecret(t, logs, mine, device)
		assertNoSecret(t, logs, other, device)
	})
	t.Run("ajout terminé par un autre compte", func(t *testing.T) {
		request := f.begin(t, 1, "")
		payload := PasskeyResponsePayload{request.Token, passkeytest.New(t, rpOrigin).Create(request.Options)}
		if _, err := f.FinishRegistration(ctx, 2, time.Now(), payload); !errors.Is(err, ErrInvalidPasskeyChallenge) {
			t.Errorf("autre compte: %v", err)
		}
		if len(f.store.passkeys) != 1 {
			t.Errorf("%d passkeys enregistrées", len(f.store.passkeys))
		}
	})
	t.Run("token absent", func(t *testing.T) {
		request, _ := f.BeginLogin(ctx)
		if _, err := f.FinishLogin(ctx, PasskeyResponsePayload{"", device.Get(request.Options)}); !errors.Is(err, ErrPasskeyLoginFailed) {
			t.Errorf("connexion: %v", err)
		}
	})
}

func TestPasskeyService_KnownCredentialIsRefused(t *testing.T) {
	f := newPasskeyFixture(t)
	device := f.register(t, 1)
	f.account(2)
	for _, userID := range []int{1, 2} {
		request := f.begin(t, userID, "")
		copied := *device
		_, err := f.FinishRegistration(context.Background(), userID, time.Now(), PasskeyResponsePayload{request.Token, copied.Create(request.Options)})
		if !errors.Is(err, repository.ErrPasskeyTaken) {
			t.Errorf("compte %d: %v", userID, err)
		}
	}
}

func TestPasskeyService_DeletedPasskeyCannotLogin(t *testing.T) {
	f := newPasskeyFixture(t)
	device := f.register(t, 1)
	device.SignCount++
	f.account(2)
	if err := f.Delete(context.Background(), 2, 1, time.Now(), noPassword); !errors.Is(err, repository.ErrPasskeyNotFound) {
		t.Error("passkey d'un autre compte supprimée")
	}
	if err := f.Delete(context.Background(), 1, 1, time.Now(), noPassword); err != nil {
		t.Fatal(err)
	}
	captureLogs(t)
	if _, err := f.login(t, device); !errors.Is(err, ErrPasskeyLoginFailed) {
		t.Errorf("connexion: %v", err)
	}
}

func TestPasskeyService_DeletedDuringLogin(t *testing.T) {
	f := newPasskeyFixture(t)
	device := f.register(t, 1)
	device.SignCount++
	f.store.beforeRecord = func() { f.store.passkeys = nil }
	if _, err := f.login(t, device); !errors.Is(err, ErrPasskeyLoginFailed) {
		t.Errorf("connexion: %v", err)
	}
}

// Lire Redis ne doit pas suffire pour terminer l'opération d'un autre navigateur.
func TestPasskeyService_RedisHoldsNoToken(t *testing.T) {
	f := newPasskeyFixture(t)
	request, err := f.BeginLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	keys := f.redis.Keys()
	if len(keys) != 1 {
		t.Fatalf("clés = %v", keys)
	}
	value, _ := f.redis.Get(keys[0])
	if strings.Contains(keys[0]+value, request.Token) {
		t.Error("token en clair dans Redis")
	}
}

func TestPasskeyService_Counter(t *testing.T) {
	synced := func(a *passkeytest.Authenticator) {
		a.SignCount, a.Flags = 0, a.Flags|passkeytest.BackupEligible|passkeytest.BackupState
	}
	t.Run("synchronisée, toujours à 0", func(t *testing.T) {
		f := newPasskeyFixture(t)
		device := f.register(t, 1, synced)
		f.expectSession(1, 2)
		for range 2 {
			if _, err := f.login(t, device); err != nil {
				t.Errorf("connexion: %v", err)
			}
		}
		if c := f.store.passkeys[0].Credential; !c.BackupEligible || !c.BackupState {
			t.Errorf("indicateurs de sauvegarde perdus: %+v", c)
		}
		// L'état de sauvegarde suit la dernière connexion.
		device.Flags &^= passkeytest.BackupState
		f.expectSession(1, 1)
		if _, err := f.login(t, device); err != nil || f.store.passkeys[0].Credential.BackupState {
			t.Errorf("état de sauvegarde: %v", err)
		}
	})
	for name, received := range map[string]uint32{"recule": 4, "stagne": 5, "revient à 0": 0} {
		t.Run(name, func(t *testing.T) {
			f := newPasskeyFixture(t)
			device := f.register(t, 1, func(a *passkeytest.Authenticator) { a.SignCount = 5 })
			device.SignCount = received
			f.store.beforeRecord = func() { t.Error("refus laissé à la base seule") }
			logs := captureLogs(t)
			if _, err := f.login(t, device); !errors.Is(err, ErrPasskeyLoginFailed) {
				t.Errorf("connexion: %v", err)
			}
			if !strings.Contains(logs.String(), "compteur recule") || strings.Contains(logs.String(), base64.RawURLEncoding.EncodeToString(device.CredentialID)) {
				t.Errorf("journal = %q", logs)
			}
			if f.store.passkeys[0].Credential.SignCount != 5 {
				t.Error("compteur modifié")
			}
		})
	}
	t.Run("dépassé par une connexion simultanée", func(t *testing.T) {
		f := newPasskeyFixture(t)
		device := f.register(t, 1)
		device.SignCount = 2
		f.store.beforeRecord = func() { f.store.passkeys[0].Credential.SignCount = 2 }
		logs := captureLogs(t)
		if _, err := f.login(t, device); !errors.Is(err, ErrPasskeyLoginFailed) || logs.Len() == 0 {
			t.Errorf("connexion: %v, journal %q", err, logs)
		}
	})
}

func TestPasskeyService_AcceptsUnrequestedExtensions(t *testing.T) {
	f := newPasskeyFixture(t)
	device := f.register(t, 1, func(a *passkeytest.Authenticator) {
		a.Extensions = map[string]any{"credProps": map[string]any{"rk": true}}
	})
	device.SignCount++
	f.expectSession(1, 1)
	if _, err := f.login(t, device); err != nil {
		t.Errorf("connexion: %v", err)
	}
}

func TestPasskeyService_FailuresAreNotRefusals(t *testing.T) {
	ctx := context.Background()
	t.Run("Redis indisponible", func(t *testing.T) {
		f := newPasskeyFixture(t)
		f.account(1)
		confirmed := f.confirmed(t, 1, "")
		f.redis.Close()
		_, beginAdd := f.BeginRegistration(ctx, 1, confirmed)
		_, finishAdd := f.FinishRegistration(ctx, 1, time.Now(), PasskeyResponsePayload{Token: "x"})
		_, beginLogin := f.BeginLogin(ctx)
		_, finishLogin := f.FinishLogin(ctx, PasskeyResponsePayload{Token: "x"})
		for name, err := range map[string]error{"demande d'ajout": beginAdd, "ajout": finishAdd, "demande de connexion": beginLogin, "connexion": finishLogin} {
			if !errors.Is(err, cache.ErrUnavailable) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
	t.Run("base indisponible", func(t *testing.T) {
		f := newPasskeyFixture(t)
		device := f.register(t, 1)
		device.SignCount++
		f.store.err = errors.New("db down")
		if _, err := f.login(t, device); !errors.Is(err, f.store.err) {
			t.Errorf("connexion: %v", err)
		}
	})
}

func TestPasskeyService_UnreadableResponses(t *testing.T) {
	f := newPasskeyFixture(t)
	f.account(1)
	captureLogs(t)
	for _, body := range []string{"", "null", "{}", "[]", `{"id":"AA","rawId":"AA","type":"public-key","response":{}}`} {
		add := f.begin(t, 1, "")
		if _, err := f.FinishRegistration(context.Background(), 1, time.Now(), PasskeyResponsePayload{add.Token, json.RawMessage(body)}); !errors.Is(err, ErrPasskeyRefused) {
			t.Errorf("ajout %q: %v", body, err)
		}
		login, _ := f.BeginLogin(context.Background())
		if _, err := f.FinishLogin(context.Background(), PasskeyResponsePayload{login.Token, json.RawMessage(body)}); !errors.Is(err, ErrPasskeyLoginFailed) {
			t.Errorf("connexion %q: %v", body, err)
		}
	}
}

func TestPasskeyService_AtMostTenPasskeys(t *testing.T) {
	f := newPasskeyFixture(t)
	for range maxPasskeys - 1 {
		f.register(t, 1)
	}
	// Deux ajouts commencés avec 9 passkeys : la limite est vérifiée à l'enregistrement aussi.
	early := f.begin(t, 1, "")
	f.register(t, 1)
	payload := PasskeyResponsePayload{early.Token, passkeytest.New(t, rpOrigin).Create(early.Options)}
	if _, err := f.FinishRegistration(context.Background(), 1, time.Now(), payload); !errors.Is(err, repository.ErrTooManyPasskeys) {
		t.Errorf("onzième passkey: %v", err)
	}
	if _, err := f.BeginRegistration(context.Background(), 1, f.confirmed(t, 1, "")); !errors.Is(err, repository.ErrTooManyPasskeys) {
		t.Errorf("demande d'une onzième passkey: %v", err)
	}
}

func TestPasskeyService_Names(t *testing.T) {
	f := newPasskeyFixture(t)
	f.register(t, 1)
	if name := f.store.passkeys[0].Name; name != "Passkey" {
		t.Errorf("nom par défaut = %q", name)
	}
	ctx := context.Background()
	for _, name := range []string{"  <b>iPhone</b> ", strings.Repeat("é", 100), "Mac 👨‍👩‍👧"} {
		if err := f.Rename(ctx, 1, 1, RenamePasskeyPayload{name}); err != nil || f.store.passkeys[0].Name != strings.TrimSpace(name) {
			t.Errorf("%q: %v, nom %q", name, err, f.store.passkeys[0].Name)
		}
	}
	for _, name := range []string{"", "   ", strings.Repeat("a", 101), "a\nb", "a\u202eb", "a\u200bb"} {
		var invalid *ValidationError
		if err := f.Rename(ctx, 1, 1, RenamePasskeyPayload{name}); !errors.As(err, &invalid) {
			t.Errorf("renommage %q: %v", name, err)
		}
		if strings.TrimSpace(name) == "" {
			continue // nom par défaut
		}
		if _, err := f.BeginRegistration(ctx, 1, BeginPasskeyPayload{Name: name}); !errors.As(err, &invalid) {
			t.Errorf("ajout %q: %v", name, err)
		}
	}
	if err := f.Rename(ctx, 2, 1, RenamePasskeyPayload{"à moi"}); !errors.Is(err, repository.ErrPasskeyNotFound) {
		t.Errorf("passkey d'un autre compte: %v", err)
	}
}

func TestPasskeyService_DeletePassesConfiguration(t *testing.T) {
	for _, google := range []bool{true, false} {
		f := newPasskeyFixture(t)
		f.account(1)
		passkeys := mocks.NewMockUserPasskeyRepository(gomock.NewController(t))
		f.Passkeys, f.GoogleEnabled = passkeys, google
		issuedAt := time.Now()
		passkeys.EXPECT().Delete(gomock.Any(), 1, 9, google, issuedAt).Return(repository.ErrLastLoginMethod)
		if err := f.Delete(context.Background(), 1, 9, issuedAt, noPassword); !errors.Is(err, repository.ErrLastLoginMethod) {
			t.Errorf("Google %v: %v", google, err)
		}
	}
}

func TestPasskeyService_RegistrationPassesSessionDate(t *testing.T) {
	f := newPasskeyFixture(t)
	f.account(1)
	request := f.begin(t, 1, "")
	passkeys := mocks.NewMockUserPasskeyRepository(gomock.NewController(t))
	f.Passkeys = passkeys
	issuedAt := time.Now().Add(-time.Hour)
	passkeys.EXPECT().Create(gomock.Any(), 1, gomock.Any(), 10, issuedAt).Return(model.Passkey{}, repository.ErrSessionOutdated)
	payload := PasskeyResponsePayload{request.Token, passkeytest.New(t, rpOrigin).Create(request.Options)}
	if _, err := f.FinishRegistration(context.Background(), 1, issuedAt, payload); !errors.Is(err, repository.ErrSessionOutdated) {
		t.Errorf("session dépassée: %v", err)
	}
}

func TestNewRelyingParty(t *testing.T) {
	for name, c := range map[string]struct {
		rpID, origins string
		want          []string
	}{
		"production":      {"setly.fr", "https://setly.fr/", []string{"https://setly.fr"}},
		"plusieurs sites": {"Setly.fr", "https://setly.fr, https://App.setly.fr:8443", []string{"https://setly.fr", "https://app.setly.fr:8443"}},
		"développement":   {"localhost", "http://localhost:4000", []string{"http://localhost:4000"}},
	} {
		if rp, err := NewRelyingParty(c.rpID, c.origins, "Setly"); err != nil || !slices.Equal(rp.Config.RPOrigins, c.want) || rp.Config.RPID != strings.ToLower(c.rpID) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, c := range map[string][2]string{
		"adresse au lieu du domaine": {"https://setly.fr", "https://setly.fr"},
		"domaine avec port":          {"localhost:4000", "http://localhost:4000"},
		"adresse IP":                 {"127.0.0.1", "http://127.0.0.1:4000"},
		"autre domaine":              {"setly.fr", "https://setly.fr,https://evil.test"},
		"domaine qui se ressemble":   {"setly.fr", "https://evilsetly.fr"},
		"sans https":                 {"setly.fr", "http://setly.fr"},
		"origine sans schéma":        {"setly.fr", "setly.fr"},
		"origine avec chemin":        {"setly.fr", "https://setly.fr/login"},
		"origine vide":               {"setly.fr", "https://setly.fr,"},
		"identité dans l'adresse":    {"setly.fr", "https://a:b@setly.fr"},
	} {
		if _, err := NewRelyingParty(c[0], c[1], "Setly"); err == nil {
			t.Errorf("%s: acceptée", name)
		}
	}
}
