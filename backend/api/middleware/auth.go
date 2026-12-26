package middleware

import (
	"context"
	"net/http"
	"setlist/api/apierror"
	"setlist/api/repository"
	"setlist/auth"
	"strconv"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

type ContextKey string

const (
	UserIDKey ContextKey = "userID"
	BandIDKey ContextKey = "bandID"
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
			userID, ok := authenticate(w, r, jwtSecret, pat, access)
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

			ctx := context.WithValue(r.Context(), UserIDKey, userID)
			ctx = context.WithValue(ctx, BandIDKey, bandID)

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// JWTAuthUserOnly authentifie l'appelant sans exiger de groupe.
func JWTAuthUserOnly(jwtSecret string, pat PATAuth) Middleware {
	return func(access PATAccess, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			userID, ok := authenticate(w, r, jwtSecret, pat, access)
			if !ok {
				return
			}

			ctx := context.WithValue(r.Context(), UserIDKey, userID)

			if bandIDStr := r.Header.Get("X-Band-ID"); bandIDStr != "" {
				if bandID, err := strconv.Atoi(bandIDStr); err == nil {
					ctx = context.WithValue(ctx, BandIDKey, bandID)
				}
			}

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// authenticate identifie l'appelant à partir de l'en-tête Authorization. En cas
// de refus, la réponse d'erreur est déjà écrite.
func authenticate(w http.ResponseWriter, r *http.Request, jwtSecret string, pat PATAuth, access PATAccess) (int, bool) {
	authHeader := r.Header.Get("Authorization")
	if authHeader == "" {
		apierror.Write(w, apierror.Unauthorized("En-tête d'autorisation manquant."))
		return 0, false
	}

	tokenString := strings.TrimPrefix(authHeader, "Bearer ")
	if tokenString == authHeader {
		apierror.Write(w, apierror.Unauthorized("Format de token invalide."))
		return 0, false
	}

	if strings.HasPrefix(tokenString, auth.APITokenPrefix) {
		return pat.authenticate(w, r, tokenString, access)
	}
	return validateJWT(w, tokenString, jwtSecret)
}

func validateJWT(w http.ResponseWriter, tokenString string, jwtSecret string) (int, bool) {
	claims := &auth.JWTClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		return []byte(jwtSecret), nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !token.Valid {
		apierror.Write(w, apierror.Unauthorized("Token invalide."))
		return 0, false
	}

	return claims.UserID, true
}
