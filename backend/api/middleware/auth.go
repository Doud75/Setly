package middleware

import (
	"context"
	"errors"
	"log"
	"net/http"
	"setlist/api/apierror"
	"setlist/api/repository"
	"setlist/auth"
	"strconv"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
)

type ContextKey string

const (
	UserIDKey ContextKey = "userID"
	BandIDKey ContextKey = "bandID"
	// SessionIssuedAtKey porte la date d'émission du JWT, absente avec un PAT.
	SessionIssuedAtKey ContextKey = "sessionIssuedAt"
)

// Middleware protège une route. Chaque route déclare ce qu'elle accepte d'un
// token d'accès personnel : RequireScope(...) ou DenyPAT.
type Middleware func(access PATAccess, next http.Handler) http.Handler

// JWTAuth authentifie l'appelant (JWT de session ou token d'accès personnel) et
// vérifie qu'il appartient au groupe de l'en-tête X-Band-ID. Si l'URL désigne aussi un
// groupe, ce doit être le même : la requête n'agit jamais sur un autre groupe que le sien.
func JWTAuth(jwtSecret string, userRepo repository.UserRepository, pat PATAuth) Middleware {
	return func(access PATAccess, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, userID, ok := authenticate(w, r, jwtSecret, userRepo, pat, access)
			if !ok {
				return
			}

			bandIDStr := r.Header.Get("X-Band-ID")
			if bandIDStr == "" {
				apierror.Write(w, apierror.InvalidRequest("En-tête X-Band-ID manquant."))
				return
			}
			bandID, err := strconv.Atoi(bandIDStr)
			if err != nil {
				apierror.Write(w, apierror.InvalidRequest("En-tête X-Band-ID invalide."))
				return
			}
			if pathBandID := r.PathValue("bandId"); pathBandID != "" && pathBandID != strconv.Itoa(bandID) {
				apierror.Write(w, apierror.InvalidRequest("Le groupe de l'URL n'est pas le groupe actif. Rechargez la page."))
				return
			}

			isMember, err := userRepo.IsUserInBand(r.Context(), userID, bandID)
			if err != nil {
				apierror.Write(w, apierror.NewServerError(apierror.ErrInternal, "Erreur lors de la vérification de l'appartenance au groupe."))
				return
			}
			if !isMember {
				apierror.Write(w, apierror.Forbidden("Vous n'êtes pas membre de ce groupe."))
				return
			}

			ctx = context.WithValue(ctx, BandIDKey, bandID)

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// JWTAuthUserOnly authentifie l'appelant sans exiger de groupe.
func JWTAuthUserOnly(jwtSecret string, userRepo repository.UserRepository, pat PATAuth) Middleware {
	return func(access PATAccess, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, _, ok := authenticate(w, r, jwtSecret, userRepo, pat, access)
			if !ok {
				return
			}

			if bandIDStr := r.Header.Get("X-Band-ID"); bandIDStr != "" {
				if bandID, err := strconv.Atoi(bandIDStr); err == nil {
					ctx = context.WithValue(ctx, BandIDKey, bandID)
				}
			}

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// authenticate identifie l'appelant à partir de l'en-tête Authorization et l'ajoute au
// contexte de la requête. En cas de refus, la réponse d'erreur est déjà écrite.
func authenticate(w http.ResponseWriter, r *http.Request, jwtSecret string, userRepo repository.UserRepository, pat PATAuth, access PATAccess) (context.Context, int, bool) {
	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		apierror.Write(w, apierror.Unauthorized("En-tête d'autorisation manquant."))
		return nil, 0, false
	}

	tokenString := strings.TrimPrefix(authHeader, "Bearer ")
	if tokenString == authHeader {
		apierror.Write(w, apierror.Unauthorized("Format de token invalide."))
		return nil, 0, false
	}

	if strings.HasPrefix(tokenString, auth.APITokenPrefix) {
		userID, ok := pat.authenticate(w, r, tokenString, access)
		return context.WithValue(r.Context(), UserIDKey, userID), userID, ok
	}

	claims, ok := validateJWT(w, tokenString, jwtSecret)
	if !ok {
		return nil, 0, false
	}
	if access.scope == "" && !requireCurrentSession(w, r, userRepo, claims) {
		return nil, 0, false
	}
	ctx := context.WithValue(r.Context(), UserIDKey, claims.UserID)
	return context.WithValue(ctx, SessionIssuedAtKey, claims.IssueTime()), claims.UserID, true
}

// requireCurrentSession refuse un JWT émis avant le dernier changement de mot de passe.
// Il est lié à DenyPAT, donc à la valeur zéro de PATAccess : une route de compte ou de
// groupe ne peut pas l'omettre. Les autres routes acceptent ce JWT jusqu'à son
// expiration, sans lire la base.
func requireCurrentSession(w http.ResponseWriter, r *http.Request, userRepo repository.UserRepository, claims *auth.JWTClaims) bool {
	changedAt, err := userRepo.GetPasswordChangedAt(r.Context(), claims.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		apierror.Write(w, apierror.Unauthorized("Token invalide."))
		return false
	}
	if err != nil {
		log.Printf("[ERROR][auth] date du changement de mot de passe: %v", err)
		apierror.Write(w, apierror.InternalError("vérification de la session"))
		return false
	}
	if auth.PredatesPasswordChange(claims.IssueTime(), changedAt) {
		apierror.Write(w, apierror.SessionOutdated())
		return false
	}
	return true
}

func validateJWT(w http.ResponseWriter, tokenString string, jwtSecret string) (*auth.JWTClaims, bool) {
	claims := &auth.JWTClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		return []byte(jwtSecret), nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !token.Valid {
		apierror.Write(w, apierror.Unauthorized("Token invalide."))
		return nil, false
	}

	return claims, true
}
