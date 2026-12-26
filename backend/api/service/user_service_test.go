package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/repository/mocks"
	"setlist/auth"
	"setlist/cache"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"go.uber.org/mock/gomock"
)

func newTestRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { client.Close() })
	return mr, client
}

func expiresIn180Days() gomock.Matcher {
	return gomock.Cond(func(expiresAt time.Time) bool {
		return (time.Until(expiresAt) - 180*24*time.Hour).Abs() < time.Minute
	})
}

func TestUserService_Signup(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockUserRepo := mocks.NewMockUserRepository(ctrl)
	mockRefreshTokenRepo := mocks.NewMockRefreshTokenRepository(ctrl)

	jwtSecret := "testsecret"
	svc := UserService{
		UserRepo:         mockUserRepo,
		RefreshTokenRepo: mockRefreshTokenRepo,
		JWTSecret:        jwtSecret,
	}

	ctx := context.Background()
	payload := AuthPayload{
		Username: "testuser",
		Password: "Password123!",
	}

	t.Run("Success", func(t *testing.T) {
		expectedUser := model.User{ID: 1, Username: "testuser"}

		mockUserRepo.EXPECT().
			CreateUser(ctx, payload.Username, gomock.Any()).
			Return(expectedUser, nil)
		mockRefreshTokenRepo.EXPECT().
			CreateUserSession(ctx, expectedUser.ID, gomock.Any(), expiresIn180Days()).
			Return(nil)

		resp, err := svc.Signup(ctx, payload)

		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp == nil {
			t.Fatal("response should not be nil")
		}
		if resp.Token == "" {
			t.Error("token should not be empty")
		}
		if resp.RefreshToken == "" {
			t.Error("refresh token should not be empty")
		}
		if len(resp.Bands) != 0 {
			t.Errorf("expected 0 bands, got %d", len(resp.Bands))
		}
	})

	t.Run("RepoError", func(t *testing.T) {
		repoErr := errors.New("database error")

		mockUserRepo.EXPECT().
			CreateUser(ctx, payload.Username, gomock.Any()).
			Return(model.User{}, repoErr)

		resp, err := svc.Signup(ctx, payload)

		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if resp != nil {
			t.Fatal("response should be nil on error")
		}
		if !errors.Is(err, repoErr) {
			t.Errorf("expected error %v, got %v", repoErr, err)
		}
	})
}

func TestUserService_Login(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockUserRepo := mocks.NewMockUserRepository(ctrl)
	mockRefreshTokenRepo := mocks.NewMockRefreshTokenRepository(ctrl)

	svc := UserService{
		UserRepo:         mockUserRepo,
		RefreshTokenRepo: mockRefreshTokenRepo,
		JWTSecret:        "testsecret",
	}

	ctx := context.Background()
	payload := LoginPayload{Username: "testuser", Password: "Password123!"}

	t.Run("LoginWithBands", func(t *testing.T) {
		hashedPw, _ := hashPasswordForTest("Password123!")
		expectedUser := model.User{ID: 1, Username: "testuser", PasswordHash: hashedPw}
		expectedBands := []model.BandWithRole{{ID: 1, Name: "Test Band", Role: "admin", IsDefault: true}}

		mockUserRepo.EXPECT().
			FindUserByUsername(ctx, payload.Username).
			Return(expectedUser, nil)
		mockUserRepo.EXPECT().
			FindBandsWithRoleByUserID(ctx, expectedUser.ID).
			Return(expectedBands, nil)
		mockRefreshTokenRepo.EXPECT().
			CreatePasswordSession(ctx, expectedUser.ID, hashedPw, gomock.Any(), expiresIn180Days()).
			Return(nil)

		resp, err := svc.Login(ctx, payload)

		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.Token == "" {
			t.Error("token should not be empty")
		}
		if len(resp.Bands) != 1 {
			t.Errorf("expected 1 band, got %d", len(resp.Bands))
		}
		if resp.DefaultBandID == nil || *resp.DefaultBandID != 1 {
			t.Errorf("expected DefaultBandID=1, got %v", resp.DefaultBandID)
		}
	})

	t.Run("LoginWithNoBands_OrphanUser", func(t *testing.T) {
		hashedPw, _ := hashPasswordForTest("Password123!")
		expectedUser := model.User{ID: 2, Username: "testuser", PasswordHash: hashedPw}

		mockUserRepo.EXPECT().
			FindUserByUsername(ctx, payload.Username).
			Return(expectedUser, nil)
		mockUserRepo.EXPECT().
			FindBandsWithRoleByUserID(ctx, expectedUser.ID).
			Return([]model.BandWithRole{}, nil)

		mockRefreshTokenRepo.EXPECT().
			CreatePasswordSession(ctx, expectedUser.ID, hashedPw, gomock.Any(), expiresIn180Days()).
			Return(nil)

		resp, err := svc.Login(ctx, payload)

		if err != nil {
			t.Fatalf("orphan user login should succeed, got error: %v", err)
		}
		if resp.Token == "" {
			t.Error("token should not be empty")
		}
		if len(resp.Bands) != 0 {
			t.Errorf("expected 0 bands for orphan user, got %d", len(resp.Bands))
		}
	})

	t.Run("InvalidPassword", func(t *testing.T) {
		hashedPw, _ := hashPasswordForTest("Password123!")
		expectedUser := model.User{ID: 3, Username: "testuser", PasswordHash: hashedPw}

		mockUserRepo.EXPECT().
			FindUserByUsername(ctx, payload.Username).
			Return(expectedUser, nil)

		resp, err := svc.Login(ctx, LoginPayload{Username: "testuser", Password: "wrongpassword"})

		if err == nil {
			t.Fatal("expected error for invalid password, got nil")
		}
		if resp != nil {
			t.Fatal("response should be nil on error")
		}
	})
}

func hashPasswordForTest(password string) (string, error) {
	return auth.HashPassword(password)
}

func TestUserService_CreateBand(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockUserRepo := mocks.NewMockUserRepository(ctrl)
	mockRefreshTokenRepo := mocks.NewMockRefreshTokenRepository(ctrl)

	svc := UserService{
		UserRepo:         mockUserRepo,
		RefreshTokenRepo: mockRefreshTokenRepo,
		JWTSecret:        "testsecret",
	}

	ctx := context.Background()

	t.Run("Success", func(t *testing.T) {
		expectedBand := model.Band{ID: 10, Name: "New Band"}

		mockUserRepo.EXPECT().
			CreateBand(ctx, "New Band", 1).
			Return(expectedBand, nil)
		mockUserRepo.EXPECT().
			FindBandsWithRoleByUserID(ctx, 1).
			Return([]model.BandWithRole{{ID: 10, Name: "New Band", IsDefault: false}}, nil)
		mockUserRepo.EXPECT().
			SetDefaultBand(ctx, 1, 10).
			Return(nil)

		band, err := svc.CreateBand(ctx, "New Band", 1)

		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if band.ID != expectedBand.ID {
			t.Errorf("expected band ID %d, got %d", expectedBand.ID, band.ID)
		}
		if band.Name != expectedBand.Name {
			t.Errorf("expected band name %s, got %s", expectedBand.Name, band.Name)
		}
	})

	t.Run("EmptyName", func(t *testing.T) {
		band, err := svc.CreateBand(ctx, "", 1)

		if !errors.Is(err, ErrBandNameRequired) {
			t.Fatalf("expected ErrBandNameRequired, got %v", err)
		}
		if band.ID != 0 {
			t.Errorf("expected zero Band on error, got ID=%d", band.ID)
		}
	})
}

func TestUserService_LeaveBand(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockUserRepo := mocks.NewMockUserRepository(ctrl)
	svc := UserService{UserRepo: mockUserRepo, JWTSecret: "testsecret"}
	ctx := context.Background()

	const userID, bandID = 10, 5

	t.Run("MemberLeaves_Success", func(t *testing.T) {
		mockUserRepo.EXPECT().GetUserRoleInBand(ctx, userID, bandID).Return("member", nil)
		mockUserRepo.EXPECT().FindBandsWithRoleByUserID(ctx, userID).Return([]model.BandWithRole{
			{ID: bandID, Name: "Band", IsDefault: false},
		}, nil)
		mockUserRepo.EXPECT().RemoveUserFromBand(ctx, bandID, userID).Return(nil)

		if err := svc.LeaveBand(ctx, userID, bandID); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("LastAdmin_Blocked", func(t *testing.T) {
		mockUserRepo.EXPECT().GetUserRoleInBand(ctx, userID, bandID).Return("admin", nil)
		mockUserRepo.EXPECT().GetAdminCountInBand(ctx, bandID).Return(1, nil)

		err := svc.LeaveBand(ctx, userID, bandID)
		if !errors.Is(err, ErrLastAdmin) {
			t.Errorf("expected ErrLastAdmin, got: %v", err)
		}
	})

	t.Run("AdminWithCoAdmin_Success", func(t *testing.T) {
		mockUserRepo.EXPECT().GetUserRoleInBand(ctx, userID, bandID).Return("admin", nil)
		mockUserRepo.EXPECT().GetAdminCountInBand(ctx, bandID).Return(2, nil)
		mockUserRepo.EXPECT().FindBandsWithRoleByUserID(ctx, userID).Return([]model.BandWithRole{
			{ID: bandID, Name: "Band", IsDefault: false},
		}, nil)
		mockUserRepo.EXPECT().RemoveUserFromBand(ctx, bandID, userID).Return(nil)

		if err := svc.LeaveBand(ctx, userID, bandID); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("NotMember_Error", func(t *testing.T) {
		mockUserRepo.EXPECT().GetUserRoleInBand(ctx, userID, bandID).Return("", pgx.ErrNoRows)

		err := svc.LeaveBand(ctx, userID, bandID)
		if !errors.Is(err, ErrNotBandMember) {
			t.Errorf("expected ErrNotBandMember, got %v", err)
		}
	})
}

func TestUserService_Signup_Validation(t *testing.T) {
	svc := UserService{}
	ctx := context.Background()

	_, err := svc.Signup(ctx, AuthPayload{Username: "ab", Password: "Password123!"})

	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected *ValidationError, got %v", err)
	}
}

func TestUserService_Login_Errors(t *testing.T) {
	ctx := context.Background()
	payload := LoginPayload{Username: "testuser", Password: "Password123!"}

	t.Run("unknown user -> ErrInvalidCredentials", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo, JWTSecret: "testsecret"}

		mockUserRepo.EXPECT().FindUserByUsername(ctx, payload.Username).Return(model.User{}, pgx.ErrNoRows)

		_, err := svc.Login(ctx, payload)
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("expected ErrInvalidCredentials, got %v", err)
		}
	})

	t.Run("wrong password -> ErrInvalidCredentials", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo, JWTSecret: "testsecret"}

		hashedPw, _ := hashPasswordForTest("Password123!")
		mockUserRepo.EXPECT().FindUserByUsername(ctx, payload.Username).
			Return(model.User{ID: 1, Username: "testuser", PasswordHash: hashedPw}, nil)

		_, err := svc.Login(ctx, LoginPayload{Username: "testuser", Password: "wrongpassword"})
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("expected ErrInvalidCredentials, got %v", err)
		}
	})

	t.Run("propagates unexpected repository errors", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo, JWTSecret: "testsecret"}

		dbErr := errors.New("connection lost")
		mockUserRepo.EXPECT().FindUserByUsername(ctx, payload.Username).Return(model.User{}, dbErr)

		_, err := svc.Login(ctx, payload)
		if !errors.Is(err, dbErr) {
			t.Fatalf("expected raw db error, got %v", err)
		}
	})
}

func TestUserService_UpdatePassword_Errors(t *testing.T) {
	ctx := context.Background()
	const userID = 1

	t.Run("user not found -> ErrUserNotFound", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo}

		mockUserRepo.EXPECT().FindUserByID(ctx, userID).Return(model.User{}, pgx.ErrNoRows)

		_, err := svc.UpdatePassword(ctx, userID, UpdatePasswordPayload{CurrentPassword: "x", NewPassword: "Password123!"})
		if !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
	})

	t.Run("wrong current password -> ErrWrongCurrentPassword", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		_, client := newTestRedis(t)
		svc := UserService{UserRepo: mockUserRepo, Redis: client}

		hashedPw, _ := hashPasswordForTest("Password123!")
		mockUserRepo.EXPECT().FindUserByID(ctx, userID).
			Return(model.User{ID: userID, PasswordHash: hashedPw}, nil)

		_, err := svc.UpdatePassword(ctx, userID, UpdatePasswordPayload{CurrentPassword: "wrong", NewPassword: "NewPassword123!"})
		if !errors.Is(err, ErrWrongCurrentPassword) {
			t.Fatalf("expected ErrWrongCurrentPassword, got %v", err)
		}
	})
}

func issueTime(t *testing.T, token string) time.Time {
	t.Helper()
	claims := &auth.JWTClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil {
		t.Fatalf("JWT illisible: %v", err)
	}
	return claims.IssueTime()
}

func TestUserService_UpdatePassword(t *testing.T) {
	ctx := context.Background()
	const userID = 1
	const newPassword = "NewPassword123!"
	currentHash, err := hashPasswordForTest("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	bands := []model.BandWithRole{{ID: 3}, {ID: 7, IsDefault: true}}
	payload := UpdatePasswordPayload{CurrentPassword: "Password123!", NewPassword: newPassword, RefreshToken: "device"}

	setup := func(t *testing.T, passwordHash string) (UserService, *mocks.MockUserRepository) {
		repo := mocks.NewMockUserRepository(gomock.NewController(t))
		repo.EXPECT().FindUserByID(ctx, userID).Return(model.User{ID: userID, PasswordHash: passwordHash}, nil)
		_, client := newTestRedis(t)
		return UserService{UserRepo: repo, JWTSecret: "testsecret", Redis: client}, repo
	}

	for name, passwordHash := range map[string]string{"changement": currentHash, "premier mot de passe": ""} {
		t.Run(name+" : ouvre une nouvelle session", func(t *testing.T) {
			svc, repo := setup(t, passwordHash)
			repo.EXPECT().FindBandsWithRoleByUserID(ctx, userID).Return(bands, nil)
			var change model.PasswordChange
			var changedAt time.Time
			repo.EXPECT().ChangePassword(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, c model.PasswordChange) (bool, error) {
				change = c
				time.Sleep(time.Millisecond)
				changedAt = time.Now()
				return true, nil
			})

			session, err := svc.UpdatePassword(ctx, userID, payload)
			if err != nil || session == nil {
				t.Fatalf("session = %v, erreur = %v", session, err)
			}
			if change.UserID != userID || change.CurrentHash != passwordHash || !auth.CheckPasswordHash(newPassword, change.NewHash) {
				t.Errorf("changement inattendu: compte %d, hash actuel %q", change.UserID, change.CurrentHash)
			}
			if change.PresentedTokenHash != mustHash(t, "device") {
				t.Error("le refresh token présenté n'est pas celui transmis au dépôt")
			}
			if session.RefreshToken == "device" || change.SessionTokenHash != mustHash(t, session.RefreshToken) {
				t.Error("le refresh token retourné n'est pas celui de la nouvelle session")
			}
			if !expiresIn180Days().Matches(change.SessionExpiresAt) {
				t.Errorf("expiration = %v", change.SessionExpiresAt)
			}
			if auth.PredatesPasswordChange(issueTime(t, session.Token), new(changedAt.Truncate(time.Microsecond))) {
				t.Error("le JWT de la nouvelle session est antérieur au changement")
			}
			if len(session.Bands) != 2 || session.DefaultBandID == nil || *session.DefaultBandID != 7 {
				t.Errorf("groupes = %+v, groupe par défaut = %v", session.Bands, session.DefaultBandID)
			}
		})
	}

	t.Run("refresh token refusé par le dépôt : aucune session", func(t *testing.T) {
		svc, repo := setup(t, currentHash)
		repo.EXPECT().FindBandsWithRoleByUserID(ctx, userID).Return(bands, nil)
		repo.EXPECT().ChangePassword(ctx, gomock.Any()).Return(false, nil)
		if session, err := svc.UpdatePassword(ctx, userID, payload); err != nil || session != nil {
			t.Errorf("session = %v, erreur = %v", session, err)
		}
	})

	t.Run("refresh token absent : aucune session", func(t *testing.T) {
		svc, repo := setup(t, currentHash)
		repo.EXPECT().ChangePassword(ctx, gomock.Cond(func(c model.PasswordChange) bool {
			return c.PresentedTokenHash == "" && c.SessionTokenHash == ""
		})).Return(false, nil)
		withoutToken := payload
		withoutToken.RefreshToken = ""
		if session, err := svc.UpdatePassword(ctx, userID, withoutToken); err != nil || session != nil {
			t.Errorf("session = %v, erreur = %v", session, err)
		}
	})

	// Le mock échoue si ChangePassword est appelé dans les trois cas suivants.
	t.Run("nouveau mot de passe invalide : rien ne change", func(t *testing.T) {
		svc, _ := setup(t, currentHash)
		invalid := payload
		invalid.NewPassword = "court"
		var ve *ValidationError
		if _, err := svc.UpdatePassword(ctx, userID, invalid); !errors.As(err, &ve) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("mauvais mot de passe actuel : rien ne change", func(t *testing.T) {
		svc, _ := setup(t, currentHash)
		wrong := payload
		wrong.CurrentPassword = "faux"
		if _, err := svc.UpdatePassword(ctx, userID, wrong); !errors.Is(err, ErrWrongCurrentPassword) {
			t.Errorf("erreur = %v", err)
		}
	})
	t.Run("groupes illisibles : rien ne change", func(t *testing.T) {
		svc, repo := setup(t, currentHash)
		down := errors.New("db down")
		repo.EXPECT().FindBandsWithRoleByUserID(ctx, userID).Return(nil, down)
		if _, err := svc.UpdatePassword(ctx, userID, payload); !errors.Is(err, down) {
			t.Errorf("erreur = %v", err)
		}
	})

	t.Run("mot de passe changé entre-temps", func(t *testing.T) {
		svc, repo := setup(t, currentHash)
		repo.EXPECT().FindBandsWithRoleByUserID(ctx, userID).Return(bands, nil)
		repo.EXPECT().ChangePassword(ctx, gomock.Any()).Return(false, repository.ErrPasswordChanged)
		if _, err := svc.UpdatePassword(ctx, userID, payload); !errors.Is(err, ErrWrongCurrentPassword) {
			t.Errorf("erreur = %v", err)
		}
	})
}

func TestUserService_UpdatePassword_LimitsAttempts(t *testing.T) {
	ctx := context.Background()
	hash, err := hashPasswordForTest("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	setup := func(t *testing.T, passwordHash string) (UserService, *mocks.MockUserRepository, *miniredis.Miniredis) {
		repo := mocks.NewMockUserRepository(gomock.NewController(t))
		repo.EXPECT().FindUserByID(ctx, 1).Return(model.User{ID: 1, PasswordHash: passwordHash}, nil).AnyTimes()
		mr, client := newTestRedis(t)
		return UserService{UserRepo: repo, JWTSecret: "testsecret", Redis: client}, repo, mr
	}
	right := UpdatePasswordPayload{CurrentPassword: "Password123!", NewPassword: "NewPassword123!"}
	wrong := UpdatePasswordPayload{CurrentPassword: "faux", NewPassword: "NewPassword123!"}
	// Un nouveau mot de passe refusé d'office ne doit pas servir à deviner l'actuel sans limite.
	probe := UpdatePasswordPayload{CurrentPassword: "faux", NewPassword: "court"}
	expect := func(t *testing.T, svc UserService, payload UpdatePasswordPayload, want error) {
		t.Helper()
		if _, err := svc.UpdatePassword(ctx, 1, payload); !errors.Is(err, want) {
			t.Fatalf("erreur = %v, attendu %v", err, want)
		}
	}

	t.Run("5 échecs bloquent même le bon mot de passe, pendant 15 minutes", func(t *testing.T) {
		svc, repo, mr := setup(t, hash)
		for i := range 5 {
			payload := wrong
			if i%2 == 1 {
				payload = probe
			}
			expect(t, svc, payload, ErrWrongCurrentPassword)
		}
		expect(t, svc, wrong, ErrTooManyAttempts)
		expect(t, svc, right, ErrTooManyAttempts)

		mr.FastForward(15*time.Minute + time.Second)
		repo.EXPECT().ChangePassword(ctx, gomock.Any()).Return(false, nil)
		expect(t, svc, right, nil)
	})

	t.Run("même compteur que Google, dans les deux sens", func(t *testing.T) {
		svc, _, _ := setup(t, hash)
		identities := IdentityService{Users: svc, Redis: svc.Redis}
		for range 3 {
			if err := identities.UnlinkGoogle(ctx, 1, PasswordConfirmationPayload{"faux"}); !errors.Is(err, ErrWrongCurrentPassword) {
				t.Fatalf("déliaison: %v", err)
			}
		}
		for range 2 {
			expect(t, svc, wrong, ErrWrongCurrentPassword)
		}
		expect(t, svc, right, ErrTooManyAttempts)
		if err := identities.UnlinkGoogle(ctx, 1, PasswordConfirmationPayload{"Password123!"}); !errors.Is(err, ErrTooManyAttempts) {
			t.Errorf("déliaison: %v", err)
		}
	})

	t.Run("le bon mot de passe remet le compteur à zéro, même si le nouveau est invalide", func(t *testing.T) {
		svc, _, _ := setup(t, hash)
		invalid := right
		invalid.NewPassword = "court"
		for range 10 { // aucun ne compte comme un échec
			var ve *ValidationError
			if _, err := svc.UpdatePassword(ctx, 1, invalid); !errors.As(err, &ve) {
				t.Fatalf("erreur = %v", err)
			}
		}
		for range 5 {
			expect(t, svc, wrong, ErrWrongCurrentPassword)
		}
		expect(t, svc, wrong, ErrTooManyAttempts)
	})

	t.Run("premier mot de passe : ni limite, ni Redis", func(t *testing.T) {
		svc, repo, mr := setup(t, "")
		mr.Close()
		repo.EXPECT().ChangePassword(ctx, gomock.Any()).Return(false, nil).Times(7)
		for range 7 {
			expect(t, svc, UpdatePasswordPayload{NewPassword: "NewPassword123!"}, nil)
		}
	})

	t.Run("sans Redis : refusé", func(t *testing.T) {
		svc, _, mr := setup(t, hash)
		mr.Close()
		expect(t, svc, right, cache.ErrUnavailable)
	})
}

func TestUserService_Login_PasswordChangedMeanwhile(t *testing.T) {
	ctx := context.Background()
	hash, err := hashPasswordForTest("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	ctrl := gomock.NewController(t)
	users, sessions := mocks.NewMockUserRepository(ctrl), mocks.NewMockRefreshTokenRepository(ctrl)
	users.EXPECT().FindUserByUsername(ctx, "zoe").Return(model.User{ID: 1, PasswordHash: hash}, nil)
	users.EXPECT().FindBandsWithRoleByUserID(ctx, 1).Return(nil, nil)
	sessions.EXPECT().CreatePasswordSession(ctx, 1, hash, gomock.Any(), gomock.Any()).Return(repository.ErrPasswordChanged)

	svc := UserService{UserRepo: users, RefreshTokenRepo: sessions, JWTSecret: "testsecret"}
	if resp, err := svc.Login(ctx, LoginPayload{"zoe", "Password123!"}); resp != nil || !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("réponse = %v, erreur = %v", resp, err)
	}
}

// Un changement de mot de passe peut suivre aussitôt l'enregistrement de la session : le
// JWT rendu à l'autre appareil doit lui être antérieur, sinon il pourrait encore créer un
// token d'accès.
func TestSessionJWTPredatesItsStorage(t *testing.T) {
	ctx := context.Background()
	hash, err := hashPasswordForTest("Password123!")
	if err != nil {
		t.Fatal(err)
	}
	ctrl := gomock.NewController(t)
	users, sessions := mocks.NewMockUserRepository(ctrl), mocks.NewMockRefreshTokenRepository(ctrl)
	users.EXPECT().FindUserByUsername(ctx, "zoe").Return(model.User{ID: 1, PasswordHash: hash}, nil)
	users.EXPECT().FindBandsWithRoleByUserID(ctx, 1).Return(nil, nil)
	users.EXPECT().FindBandsByUserID(ctx, 1).Return(nil, nil)

	var storedAt time.Time
	stored := func() error {
		time.Sleep(time.Millisecond)
		storedAt = time.Now()
		return nil
	}
	sessions.EXPECT().CreatePasswordSession(ctx, 1, hash, gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, int, string, string, time.Time) error { return stored() })
	sessions.EXPECT().FindRefreshToken(ctx, gomock.Any()).
		Return(model.RefreshToken{UserID: 1, ExpiresAt: time.Now().Add(time.Hour)}, nil)
	sessions.EXPECT().RotateRefreshToken(ctx, 1, gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, int, string, string, time.Time) error { return stored() })

	login, err := UserService{UserRepo: users, RefreshTokenRepo: sessions, JWTSecret: "s"}.Login(ctx, LoginPayload{"zoe", "Password123!"})
	if err != nil {
		t.Fatal(err)
	}
	if !auth.PredatesPasswordChange(issueTime(t, login.Token), &storedAt) {
		t.Error("connexion : JWT émis après l'enregistrement de la session")
	}

	refreshed, err := AuthService{UserRepo: users, RefreshTokenRepo: sessions, JWTSecret: "s"}.RefreshAccessToken(ctx, "device")
	if err != nil {
		t.Fatal(err)
	}
	if !auth.PredatesPasswordChange(issueTime(t, refreshed.Token), &storedAt) {
		t.Error("renouvellement : JWT émis après l'enregistrement de la session")
	}
}

func TestUserService_InviteMember_Errors(t *testing.T) {
	ctx := context.Background()
	const bandID, inviterID = 5, 7

	t.Run("already member -> ErrAlreadyBandMember", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo}

		existing := model.User{ID: 42, Username: "member"}
		mockUserRepo.EXPECT().FindUserByUsername(ctx, "member").Return(existing, nil)
		mockUserRepo.EXPECT().IsUserInBand(ctx, existing.ID, bandID).Return(true, nil)

		_, err := svc.InviteMember(ctx, bandID, inviterID, InviteMemberPayload{Username: "member"})
		if !errors.Is(err, ErrAlreadyBandMember) {
			t.Fatalf("expected ErrAlreadyBandMember, got %v", err)
		}
	})

	t.Run("unknown user without password -> ErrUserPasswordRequired", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()

		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo}

		mockUserRepo.EXPECT().FindUserByUsername(ctx, "newuser").Return(model.User{}, pgx.ErrNoRows)

		_, err := svc.InviteMember(ctx, bandID, inviterID, InviteMemberPayload{Username: "newuser"})
		if !errors.Is(err, ErrUserPasswordRequired) {
			t.Fatalf("expected ErrUserPasswordRequired, got %v", err)
		}
	})

	t.Run("empty username -> ValidationError", func(t *testing.T) {
		svc := UserService{}

		_, err := svc.InviteMember(ctx, bandID, inviterID, InviteMemberPayload{Username: ""})

		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("expected *ValidationError, got %v", err)
		}
	})
}

// Aucun EXPECT sur AddUserToBand : gomock échoue si un compte existant est ajouté
// sans son accord.
func TestUserService_InviteMember_ExistingAccount(t *testing.T) {
	ctx := context.Background()
	const bandID, inviterID = 5, 7
	existing := model.User{ID: 42, Username: "zoe"}
	dbDown := errors.New("db down")

	cases := []struct {
		name      string
		createErr error
		want      InviteMemberResult
		wantErr   error
	}{
		{"pending invitation", nil, InviteMemberResult{Status: MemberInvited, Username: "zoe"}, nil},
		{"joined meanwhile", repository.ErrAlreadyMember, InviteMemberResult{}, ErrAlreadyBandMember},
		{"database failure", dbDown, InviteMemberResult{}, dbDown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			users := mocks.NewMockUserRepository(ctrl)
			invitations := mocks.NewMockMemberInvitationRepository(ctrl)
			svc := UserService{UserRepo: users, MemberInvitationRepo: invitations}

			users.EXPECT().FindUserByUsername(ctx, "zoe").Return(existing, nil)
			users.EXPECT().IsUserInBand(ctx, existing.ID, bandID).Return(false, nil)
			invitations.EXPECT().Create(ctx, bandID, existing.ID, inviterID).Return(tc.createErr)

			got, err := svc.InviteMember(ctx, bandID, inviterID, InviteMemberPayload{Username: " zoe "})
			if !errors.Is(err, tc.wantErr) || got != tc.want {
				t.Errorf("got %+v, %v; want %+v, %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestUserService_InviteMember_NewAccountIsAdded(t *testing.T) {
	ctx := context.Background()
	const bandID, inviterID = 5, 7
	password := "StrongPass1!"
	created := model.User{ID: 43, Username: "nouveau"}

	ctrl := gomock.NewController(t)
	users := mocks.NewMockUserRepository(ctrl)
	svc := UserService{UserRepo: users, MemberInvitationRepo: mocks.NewMockMemberInvitationRepository(ctrl)}
	users.EXPECT().FindUserByUsername(ctx, "nouveau").Return(model.User{}, pgx.ErrNoRows)
	users.EXPECT().CreateUserAndAddToBand(ctx, bandID, "nouveau", gomock.Not(password), "member").Return(created, nil)

	got, err := svc.InviteMember(ctx, bandID, inviterID, InviteMemberPayload{Username: "nouveau", Password: &password})
	want := InviteMemberResult{Status: MemberAdded, Username: "nouveau", User: created}
	if err != nil || got != want {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestUserService_ChangeMemberRole(t *testing.T) {
	ctx := context.Background()
	const targetUserID, bandID = 10, 5

	t.Run("PromoteMemberToAdmin_Success", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo}

		mockUserRepo.EXPECT().GetUserRoleInBand(ctx, targetUserID, bandID).Return("member", nil)
		mockUserRepo.EXPECT().UpdateUserRoleInBand(ctx, targetUserID, bandID, "admin").Return(nil)

		if err := svc.ChangeMemberRole(ctx, bandID, targetUserID, "admin"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("DemoteAdminWithCoAdmin_Success", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo}

		mockUserRepo.EXPECT().GetUserRoleInBand(ctx, targetUserID, bandID).Return("admin", nil)
		mockUserRepo.EXPECT().GetAdminCountInBand(ctx, bandID).Return(2, nil)
		mockUserRepo.EXPECT().UpdateUserRoleInBand(ctx, targetUserID, bandID, "member").Return(nil)

		if err := svc.ChangeMemberRole(ctx, bandID, targetUserID, "member"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("DemoteLastAdmin_Blocked", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo}

		mockUserRepo.EXPECT().GetUserRoleInBand(ctx, targetUserID, bandID).Return("admin", nil)
		mockUserRepo.EXPECT().GetAdminCountInBand(ctx, bandID).Return(1, nil)

		err := svc.ChangeMemberRole(ctx, bandID, targetUserID, "member")
		if !errors.Is(err, ErrCannotDemoteLastAdmin) {
			t.Errorf("expected ErrCannotDemoteLastAdmin, got %v", err)
		}
	})

	t.Run("InvalidRole_Rejected", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo}

		// aucun appel repo attendu : le rôle est rejeté avant.
		err := svc.ChangeMemberRole(ctx, bandID, targetUserID, "superadmin")
		if !errors.Is(err, ErrInvalidRole) {
			t.Errorf("expected ErrInvalidRole, got %v", err)
		}
	})

	t.Run("NotMember_Error", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo}

		mockUserRepo.EXPECT().GetUserRoleInBand(ctx, targetUserID, bandID).Return("", pgx.ErrNoRows)

		err := svc.ChangeMemberRole(ctx, bandID, targetUserID, "admin")
		if !errors.Is(err, ErrNotBandMember) {
			t.Errorf("expected ErrNotBandMember, got %v", err)
		}
	})

	t.Run("SameRole_NoOp", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		defer ctrl.Finish()
		mockUserRepo := mocks.NewMockUserRepository(ctrl)
		svc := UserService{UserRepo: mockUserRepo}

		// déjà admin : pas d'UPDATE attendu.
		mockUserRepo.EXPECT().GetUserRoleInBand(ctx, targetUserID, bandID).Return("admin", nil)

		if err := svc.ChangeMemberRole(ctx, bandID, targetUserID, "admin"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestUserService_SetDefaultBand_NotMember(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	mockUserRepo := mocks.NewMockUserRepository(ctrl)
	svc := UserService{UserRepo: mockUserRepo}
	ctx := context.Background()

	mockUserRepo.EXPECT().IsUserInBand(ctx, 1, 5).Return(false, nil)

	if err := svc.SetDefaultBand(ctx, 1, 5); !errors.Is(err, ErrBandNotFoundOrNotMember) {
		t.Fatalf("expected ErrBandNotFoundOrNotMember, got %v", err)
	}
}

func TestUserService_Login_SessionLimit(t *testing.T) {
	ctx := context.Background()
	const password = "Password123!"
	hash, err := hashPasswordForTest(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	user := model.User{ID: 1, Username: "testuser", PasswordHash: hash}

	userRepo := mocks.NewMockUserRepository(gomock.NewController(t))
	userRepo.EXPECT().FindUserByUsername(ctx, user.Username).Return(user, nil).AnyTimes()
	userRepo.EXPECT().FindBandsWithRoleByUserID(ctx, user.ID).Return(nil, nil).AnyTimes()
	userRepo.EXPECT().FindBandsByUserID(ctx, user.ID).Return(nil, nil).AnyTimes()
	repo := newFakeRefreshTokenRepo()
	users := UserService{UserRepo: userRepo, RefreshTokenRepo: repo, JWTSecret: "testsecret"}
	sessions := AuthService{UserRepo: userRepo, RefreshTokenRepo: repo, JWTSecret: "testsecret"}

	login := func() string {
		t.Helper()
		resp, err := users.Login(ctx, LoginPayload{Username: user.Username, Password: password})
		if err != nil {
			t.Fatalf("login: %v", err)
		}
		return resp.RefreshToken
	}

	var devices []string
	for i := 0; i < 10; i++ {
		devices = append(devices, login())
	}

	// Le premier appareil connecté se rafraîchit : le deuxième devient le moins récent.
	resp, err := sessions.RefreshAccessToken(ctx, devices[0])
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	devices[0] = resp.RefreshToken

	devices = append(devices, login())

	for i, token := range devices {
		_, found := repo.tokens[mustHash(t, token)]
		if evicted := i == 1; found == evicted {
			t.Errorf("device %d: present=%v, expected evicted=%v", i, found, evicted)
		}
	}
}
