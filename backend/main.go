package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"setlist/api/handler"
	"setlist/api/middleware"
	"setlist/api/model"
	"setlist/api/repository"
	"setlist/api/service"
	"setlist/auth/oauth"
	"setlist/cache"
	"setlist/config"
	"setlist/db"
	"setlist/mailer"
	"time"

	"github.com/redis/go-redis/v9"
)

func main() {
	cfg := config.Load()
	dbPool := db.NewConnection(cfg.DatabaseURL)
	defer dbPool.Close()

	passwordResetRepo := &repository.PgPasswordResetRepository{DB: dbPool}
	if len(os.Args) > 1 {
		resets := service.PasswordResetService{
			Users:  service.UserService{UserRepo: &repository.PgUserRepository{DB: dbPool}},
			Resets: passwordResetRepo,
		}
		if err := runCommand(context.Background(), os.Args[1:], cfg.PublicURL, resets, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "Erreur :", err)
			dbPool.Close()
			os.Exit(1)
		}
		return
	}

	refreshTokenRepo := &repository.PgRefreshTokenRepository{DB: dbPool}
	emailRepo := &repository.PgUserEmailRepository{DB: dbPool}
	invitationRepo := &repository.PgInvitationRepository{DB: dbPool}
	app := newApp(cfg, cache.NewClient(cfg.RedisURL), repositories{
		users:             &repository.PgUserRepository{DB: dbPool},
		refreshTokens:     refreshTokenRepo,
		emails:            emailRepo,
		interludes:        &repository.PgInterludeRepository{DB: dbPool},
		infos:             &repository.PgInfoRepository{DB: dbPool},
		songs:             &repository.PgSongRepository{DB: dbPool},
		setlists:          &repository.PgSetlistRepository{DB: dbPool},
		invitations:       invitationRepo,
		memberInvitations: &repository.PgMemberInvitationRepository{DB: dbPool},
		apiTokens:         &repository.PgAPITokenRepository{DB: dbPool},
		identities:        &repository.PgUserIdentityRepository{DB: dbPool},
		passkeys:          &repository.PgUserPasskeyRepository{DB: dbPool},
		passwordResets:    passwordResetRepo,
	})

	go func() {
		cleanExpired(context.Background(), refreshTokenRepo, invitationRepo, emailRepo, passwordResetRepo)
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			cleanExpired(context.Background(), refreshTokenRepo, invitationRepo, emailRepo, passwordResetRepo)
		}
	}()

	port := "8089"
	address := fmt.Sprintf("0.0.0.0:%s", port)
	fmt.Printf("Backend server starting on %s\n", address)
	if err := http.ListenAndServe(address, app); err != nil {
		log.Fatalf("Could not start server: %s\n", err)
	}
}

const usage = "commandes : reset-link <nom d'utilisateur>"

// runCommand exécute une commande lancée sur le serveur, au lieu de démarrer l'API.
func runCommand(ctx context.Context, args []string, origin string, resets service.PasswordResetService, out io.Writer) error {
	if len(args) != 2 || args[0] != "reset-link" {
		return errors.New(usage)
	}
	publicURL, err := service.ParsePublicURL(origin)
	if err != nil {
		return err
	}
	resets.PublicURL = publicURL
	link, err := resets.CreateLink(ctx, args[1])
	if errors.Is(err, service.ErrUserNotFound) {
		return errors.New("aucun compte ne porte ce nom d'utilisateur")
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Lien pour « %s », valable 1 heure et une seule fois :\n%s\n", args[1], link)
	return err
}

type repositories struct {
	users             repository.UserRepository
	refreshTokens     repository.RefreshTokenRepository
	emails            repository.UserEmailRepository
	interludes        repository.InterludeRepository
	infos             repository.InfoRepository
	songs             repository.SongRepository
	setlists          repository.SetlistRepository
	invitations       repository.InvitationRepository
	memberInvitations repository.MemberInvitationRepository
	apiTokens         repository.APITokenRepository
	identities        repository.UserIdentityRepository
	passkeys          repository.UserPasskeyRepository
	passwordResets    repository.PasswordResetRepository
}

// newApp câble les services et les handlers, puis enregistre les routes.
func newApp(cfg config.Config, redisClient *redis.Client, repos repositories) *http.ServeMux {
	rateLimiter := middleware.NewRateLimiter(
		cfg.RateLimitEnabled,
		redisClient,
		middleware.ParseTrustedProxies(cfg.TrustedProxies),
	)

	emailService := newEmailService(cfg, service.EmailService{Users: repos.users, Emails: repos.emails, Redis: redisClient})

	userService := service.UserService{
		UserRepo:             repos.users,
		RefreshTokenRepo:     repos.refreshTokens,
		MemberInvitationRepo: repos.memberInvitations,
		JWTSecret:            cfg.JWTSecret,
		Email:                emailService,
		Redis:                redisClient,
	}
	authService := service.AuthService{
		UserRepo:         repos.users,
		RefreshTokenRepo: repos.refreshTokens,
		JWTSecret:        cfg.JWTSecret,
	}
	userHandler := handler.UserHandler{UserService: userService, ClientIP: rateLimiter.ClientIP}
	authHandler := handler.AuthHandler{AuthService: authService}
	bandHandler := handler.BandHandler{UserService: userService}

	interludeService := service.InterludeService{InterludeRepo: repos.interludes}
	interludeHandler := handler.InterludeHandler{InterludeService: interludeService}

	infoHandler := handler.InfoHandler{InfoRepo: repos.infos, UserRepo: repos.users, Cache: redisClient, EmailEnabled: emailService != nil}

	songService := service.SongService{SongRepo: repos.songs, Cache: redisClient}
	songHandler := handler.SongHandler{SongService: songService}

	setlistService := service.SetlistService{SetlistRepo: repos.setlists, InterludeRepo: repos.interludes, SongRepo: repos.songs, Cache: redisClient}
	setlistHandler := handler.SetlistHandler{SetlistService: setlistService}

	invitationService := service.InvitationService{InvitationRepo: repos.invitations, MemberInvitationRepo: repos.memberInvitations, UserRepo: repos.users}
	invitationHandler := handler.InvitationHandler{InvitationService: invitationService}

	apiTokenService := service.APITokenService{APITokenRepo: repos.apiTokens}
	apiTokenHandler := handler.APITokenHandler{APITokenService: apiTokenService}

	passkeyService := newPasskeyService(cfg, service.PasskeyService{
		Users:         userService,
		Passkeys:      repos.passkeys,
		Redis:         redisClient,
		GoogleEnabled: cfg.GoogleEnabled(),
	})

	passwordResetService := service.PasswordResetService{Users: userService, Resets: repos.passwordResets, Email: emailService}
	if emailService != nil {
		passwordResetService.PublicURL = emailService.PublicURL
	}

	identityService := service.IdentityService{
		Users:      userService,
		Identities: repos.identities,
		Redis:      redisClient,
	}
	if cfg.GoogleEnabled() {
		identityService.Google = oauth.NewGoogleProvider(cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.GoogleRedirectURL)
	} else {
		log.Println("[google] GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET ou GOOGLE_REDIRECT_URL absent : connexion Google désactivée.")
	}
	identityHandler := handler.IdentityHandler{IdentityService: identityService}

	patAuth := middleware.NewPATAuth(apiTokenService, rateLimiter)

	return newRouter(routerDeps{
		auth:         middleware.JWTAuth(cfg.JWTSecret, repos.users, patAuth),
		authUserOnly: middleware.JWTAuthUserOnly(cfg.JWTSecret, repos.users, patAuth),
		admin:        middleware.AdminOnly(repos.users),
		rateLimiter:  rateLimiter,

		userHandler:          userHandler,
		authHandler:          authHandler,
		bandHandler:          bandHandler,
		infoHandler:          infoHandler,
		invitationHandler:    invitationHandler,
		setlistHandler:       setlistHandler,
		songHandler:          songHandler,
		interludeHandler:     interludeHandler,
		apiTokenHandler:      apiTokenHandler,
		identityHandler:      identityHandler,
		googleEnabled:        cfg.GoogleEnabled(),
		emailHandler:         handler.EmailHandler{EmailService: emailService, ClientIP: rateLimiter.ClientIP},
		emailEnabled:         emailService != nil,
		passwordResetHandler: handler.PasswordResetHandler{PasswordResetService: passwordResetService, ClientIP: rateLimiter.ClientIP},
		passkeyHandler:       handler.PasskeyHandler{PasskeyService: passkeyService},
		passkeyEnabled:       passkeyService != nil,
	})
}

// cleanExpired supprime ce qui a expiré. L'échec d'un nettoyage n'empêche pas les autres.
func cleanExpired(
	ctx context.Context,
	refreshTokens interface{ CleanExpiredTokens(context.Context) error },
	invitations interface{ CleanExpiredInvitations(context.Context) error },
	emails interface{ CleanExpired(context.Context) error },
	passwordResets interface{ CleanExpired(context.Context) error },
) {
	if err := refreshTokens.CleanExpiredTokens(ctx); err != nil {
		log.Printf("[cleanup] refresh tokens: %v", err)
	}
	if err := invitations.CleanExpiredInvitations(ctx); err != nil {
		log.Printf("[cleanup] invitations: %v", err)
	}
	if err := emails.CleanExpired(ctx); err != nil {
		log.Printf("[cleanup] confirmations d'email: %v", err)
	}
	if err := passwordResets.CleanExpired(ctx); err != nil {
		log.Printf("[cleanup] liens de réinitialisation: %v", err)
	}
}

func smtpConfig(cfg config.Config) mailer.SMTPConfig {
	return mailer.SMTPConfig{
		Host:     cfg.SMTPHost,
		Port:     cfg.SMTPPort,
		Username: cfg.SMTPUsername,
		Password: cfg.SMTPPassword,
		From:     cfg.SMTPFrom,
	}
}

// newEmailService complète base, ou retourne nil si l'envoi d'emails n'est pas configuré ou
// l'est mal : le reste de l'application fonctionne sans lui.
func newEmailService(cfg config.Config, base service.EmailService) *service.EmailService {
	if !cfg.EmailEnabled() {
		log.Println("[email] SMTP_HOST, SMTP_PORT, SMTP_USERNAME, SMTP_PASSWORD, SMTP_FROM ou ORIGIN absent : emails désactivés.")
		return nil
	}
	sender, err := mailer.NewSMTPSender(smtpConfig(cfg))
	if err != nil {
		log.Printf("[ERROR][email] %v : emails désactivés.", err)
		return nil
	}
	publicURL, err := service.ParsePublicURL(cfg.PublicURL)
	if err != nil {
		log.Printf("[ERROR][email] %v : emails désactivés.", err)
		return nil
	}
	base.Sender = sender
	base.PublicURL = publicURL
	return &base
}

// newPasskeyService complète base, ou retourne nil si les passkeys ne sont pas configurées ou
// le sont mal : le reste de l'application fonctionne sans elles.
func newPasskeyService(cfg config.Config, base service.PasskeyService) *service.PasskeyService {
	if cfg.WebAuthnRPID == "" && cfg.WebAuthnRPOrigins == "" && cfg.WebAuthnRPName == "" {
		log.Println("[passkey] WEBAUTHN_RP_ID, WEBAUTHN_RP_ORIGINS et WEBAUTHN_RP_NAME absents : passkeys désactivées.")
		return nil
	}
	if !cfg.PasskeyEnabled() {
		log.Println("[ERROR][passkey] configuration incomplète, WEBAUTHN_RP_ID, WEBAUTHN_RP_ORIGINS et WEBAUTHN_RP_NAME sont tous nécessaires : passkeys désactivées.")
		return nil
	}
	relyingParty, err := service.NewRelyingParty(cfg.WebAuthnRPID, cfg.WebAuthnRPOrigins, cfg.WebAuthnRPName)
	if err != nil {
		log.Printf("[ERROR][passkey] %v : passkeys désactivées.", err)
		return nil
	}
	base.RelyingParty = relyingParty
	return &base
}

type routerDeps struct {
	auth         middleware.Middleware
	authUserOnly middleware.Middleware
	admin        func(http.Handler) http.Handler
	rateLimiter  *middleware.RateLimiter

	userHandler          handler.UserHandler
	authHandler          handler.AuthHandler
	bandHandler          handler.BandHandler
	infoHandler          handler.InfoHandler
	invitationHandler    handler.InvitationHandler
	setlistHandler       handler.SetlistHandler
	songHandler          handler.SongHandler
	interludeHandler     handler.InterludeHandler
	apiTokenHandler      handler.APITokenHandler
	identityHandler      handler.IdentityHandler
	googleEnabled        bool
	emailHandler         handler.EmailHandler
	emailEnabled         bool
	passwordResetHandler handler.PasswordResetHandler
	passkeyHandler       handler.PasskeyHandler
	passkeyEnabled       bool
}

// newRouter enregistre toutes les routes. Chaque route protégée déclare le scope
// exigé d'un token d'accès personnel, ou middleware.DenyPAT pour les refuser tous.
// DenyPAT refuse aussi un JWT émis avant le dernier changement de mot de passe : toute
// route qui touche au compte, à ses accès ou à la composition d'un groupe doit l'utiliser.
func newRouter(d routerDeps) *http.ServeMux {
	bandsRead := middleware.RequireScope(model.ScopeBandsRead)
	setlistsRead := middleware.RequireScope(model.ScopeSetlistsRead)
	setlistsWrite := middleware.RequireScope(model.ScopeSetlistsWrite)
	songsRead := middleware.RequireScope(model.ScopeSongsRead)
	songsWrite := middleware.RequireScope(model.ScopeSongsWrite)
	interludesRead := middleware.RequireScope(model.ScopeInterludesRead)
	interludesWrite := middleware.RequireScope(model.ScopeInterludesWrite)

	mux := http.NewServeMux()

	mux.Handle("/api/auth/login", d.rateLimiter.LimitMiddleware(handler.Wrap(d.userHandler.Login)))
	mux.Handle("/api/auth/signup", d.rateLimiter.LimitMiddleware(handler.Wrap(d.userHandler.Signup)))
	mux.Handle("/api/auth/refresh", handler.Wrap(d.authHandler.RefreshToken))
	mux.Handle("/api/auth/logout", handler.Wrap(d.authHandler.Logout))
	mux.Handle("PUT /api/user/password", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.userHandler.UpdatePassword)))
	mux.Handle("GET /api/user/info", d.authUserOnly(bandsRead, handler.Wrap(d.infoHandler.GetCurrentUserInfo)))
	mux.Handle("GET /api/user/bands", d.authUserOnly(bandsRead, handler.Wrap(d.bandHandler.GetUserBands)))
	mux.Handle("PUT /api/user/default-band", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.bandHandler.SetDefaultBand)))

	mux.Handle("GET /api/user/invitations", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.invitationHandler.ListReceived)))
	mux.Handle("POST /api/user/invitations/{id}/accept", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.invitationHandler.AcceptReceived)))
	mux.Handle("DELETE /api/user/invitations/{id}", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.invitationHandler.DeclineReceived)))

	mux.Handle("POST /api/user/api-tokens", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.apiTokenHandler.Create)))
	mux.Handle("GET /api/user/api-tokens", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.apiTokenHandler.List)))
	mux.Handle("DELETE /api/user/api-tokens/{id}", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.apiTokenHandler.Revoke)))

	// Lisible même sans Google : l'écran du compte doit savoir s'il existe un mot de passe.
	mux.Handle("GET /api/user/identities", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.identityHandler.List)))
	if d.googleEnabled {
		mux.Handle("POST /api/auth/google/start", d.rateLimiter.LimitMiddleware(handler.Wrap(d.identityHandler.StartGoogleLogin)))
		mux.Handle("POST /api/auth/google/callback", d.rateLimiter.LimitMiddleware(handler.Wrap(d.identityHandler.GoogleCallback)))
		mux.Handle("POST /api/auth/google/complete-signup", d.rateLimiter.LimitMiddleware(handler.Wrap(d.identityHandler.CompleteGoogleSignup)))
		mux.Handle("POST /api/user/identities/google/start", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.identityHandler.StartGoogleLink)))
		mux.Handle("POST /api/user/identities/google", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.identityHandler.LinkGoogle)))
		mux.Handle("POST /api/user/identities/google/confirm/start", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.identityHandler.StartGoogleConfirmation)))
		mux.Handle("POST /api/user/identities/google/confirm", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.identityHandler.ConfirmWithGoogle)))
		mux.Handle("DELETE /api/user/identities/google", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.identityHandler.UnlinkGoogle)))
	}

	// Toujours là : un lien peut venir de la commande du serveur. Voir runCommand.
	mux.Handle("POST /api/auth/password/reset", d.rateLimiter.LimitRequests("password-reset", handler.Wrap(d.passwordResetHandler.Reset)))

	if d.emailEnabled {
		mux.Handle("POST /api/auth/password/forgot", d.rateLimiter.LimitRequests("password-forgot", handler.Wrap(d.passwordResetHandler.Request)))
		mux.Handle("GET /api/user/email", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.emailHandler.Get)))
		mux.Handle("PUT /api/user/email", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.emailHandler.Request)))
		mux.Handle("DELETE /api/user/email", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.emailHandler.Remove)))
		mux.Handle("POST /api/user/email/resend", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.emailHandler.Resend)))
		mux.Handle("POST /api/auth/email/confirm", d.rateLimiter.LimitMiddleware(handler.Wrap(d.emailHandler.Confirm)))
	}

	if d.passkeyEnabled {
		mux.Handle("POST /api/auth/passkey/begin", d.rateLimiter.LimitRequests("passkey-begin", handler.Wrap(d.passkeyHandler.BeginLogin)))
		mux.Handle("POST /api/auth/passkey/finish", d.rateLimiter.LimitMiddleware(handler.Wrap(d.passkeyHandler.FinishLogin)))
		mux.Handle("GET /api/user/passkeys", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.passkeyHandler.List)))
		mux.Handle("POST /api/user/passkeys/register/begin", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.passkeyHandler.BeginRegistration)))
		mux.Handle("POST /api/user/passkeys/register/finish", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.passkeyHandler.FinishRegistration)))
		mux.Handle("PATCH /api/user/passkeys/{id}", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.passkeyHandler.Rename)))
		mux.Handle("DELETE /api/user/passkeys/{id}", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.passkeyHandler.Delete)))
	}

	mux.Handle("POST /api/bands", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.bandHandler.CreateBand)))
	mux.Handle("GET /api/bands/{bandId}/members", d.auth(bandsRead, handler.Wrap(d.bandHandler.GetMembers)))
	mux.Handle("POST /api/bands/{bandId}/members", d.auth(middleware.DenyPAT, d.admin(handler.Wrap(d.bandHandler.InviteMember))))
	mux.Handle("PUT /api/bands/{bandId}/members/{userId}/role", d.auth(middleware.DenyPAT, d.admin(handler.Wrap(d.bandHandler.UpdateMemberRole))))
	mux.Handle("DELETE /api/bands/{bandId}/members/{userId}", d.auth(middleware.DenyPAT, d.admin(handler.Wrap(d.bandHandler.RemoveMember))))
	mux.Handle("DELETE /api/bands/{bandId}/members/me", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.bandHandler.LeaveBand)))

	mux.Handle("POST /api/bands/{bandId}/invitations", d.auth(middleware.DenyPAT, d.admin(handler.Wrap(d.invitationHandler.CreateInvitation))))
	mux.Handle("GET /api/bands/{bandId}/member-invitations", d.auth(middleware.DenyPAT, d.admin(handler.Wrap(d.invitationHandler.ListPending))))
	mux.Handle("DELETE /api/bands/{bandId}/member-invitations/{id}", d.auth(middleware.DenyPAT, d.admin(handler.Wrap(d.invitationHandler.CancelPending))))
	mux.Handle("GET /api/invitations/{token}", handler.Wrap(d.invitationHandler.GetInvitation))
	mux.Handle("POST /api/invitations/{token}/accept", d.authUserOnly(middleware.DenyPAT, handler.Wrap(d.invitationHandler.AcceptInvitation)))

	mux.Handle("POST /api/setlist", d.auth(setlistsWrite, handler.Wrap(d.setlistHandler.CreateSetlist)))
	mux.Handle("GET /api/setlist", d.auth(setlistsRead, handler.Wrap(d.setlistHandler.GetSetlists)))
	mux.Handle("GET /api/setlist/{id}", d.auth(setlistsRead, handler.Wrap(d.setlistHandler.GetSetlistDetails)))
	mux.Handle("PUT /api/setlist/{id}", d.auth(setlistsWrite, handler.Wrap(d.setlistHandler.UpdateSetlist)))
	mux.Handle("DELETE /api/setlist/{id}", d.auth(setlistsWrite, d.admin(handler.Wrap(d.setlistHandler.DeleteSetlist))))

	mux.Handle("POST /api/setlist/{id}/duplicate", d.auth(setlistsWrite, handler.Wrap(d.setlistHandler.DuplicateSetlist)))
	mux.Handle("POST /api/setlist/{id}/items", d.auth(setlistsWrite, handler.Wrap(d.setlistHandler.AddItem)))
	mux.Handle("PUT /api/setlist/{id}/items/order", d.auth(setlistsWrite, handler.Wrap(d.setlistHandler.UpdateItemOrder)))
	mux.Handle("PUT /api/setlist/item/{itemId}", d.auth(setlistsWrite, handler.Wrap(d.setlistHandler.UpdateItem)))
	mux.Handle("DELETE /api/setlist/item/{itemId}", d.auth(setlistsWrite, d.admin(handler.Wrap(d.setlistHandler.DeleteItem))))

	mux.Handle("POST /api/song", d.auth(songsWrite, handler.Wrap(d.songHandler.CreateSong)))
	mux.Handle("GET /api/song", d.auth(songsRead, handler.Wrap(d.songHandler.GetSongs)))
	mux.Handle("GET /api/song/{id}", d.auth(songsRead, handler.Wrap(d.songHandler.GetSong)))
	mux.Handle("PUT /api/song/{id}", d.auth(songsWrite, handler.Wrap(d.songHandler.UpdateSong)))
	mux.Handle("DELETE /api/song/{id}", d.auth(songsWrite, d.admin(handler.Wrap(d.songHandler.DeleteSong))))

	mux.Handle("POST /api/interlude", d.auth(interludesWrite, handler.Wrap(d.interludeHandler.CreateInterlude)))
	mux.Handle("GET /api/interlude", d.auth(interludesRead, handler.Wrap(d.interludeHandler.GetInterludes)))
	mux.Handle("PUT /api/interlude/{id}", d.auth(interludesWrite, handler.Wrap(d.interludeHandler.UpdateInterlude)))

	// Ce que le backend a réellement activé : une configuration remplie peut être invalide.
	mux.HandleFunc("GET /api/features", func(w http.ResponseWriter, _ *http.Request) {
		handler.RespondOK(w, map[string]bool{"email": d.emailEnabled, "passkey": d.passkeyEnabled})
	})

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status": "ok"}`))
	})

	return mux
}
