package middleware

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"setlist/api/apierror"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// Fenêtre de débit : max rateMaxInWindow requêtes par rateWindow.
	rateWindow      = 12 * time.Second
	rateMaxInWindow = 5
	// Durée de vie du compteur d'échecs (reset glissant en cas d'inactivité).
	failTTL = 15 * time.Minute
)

// RateLimiter applique la limitation de débit et la protection brute-force.
// L'état est stocké dans Redis pour être partagé entre instances et survivre
// aux redémarrages de conteneurs.
type RateLimiter struct {
	client         *redis.Client
	enabled        bool
	trustedProxies []*net.IPNet
}

// NewRateLimiter crée un RateLimiter. Si client est nil (Redis indisponible),
// le middleware fonctionne en fail-open (laisse passer les requêtes).
func NewRateLimiter(enabled bool, client *redis.Client, trustedProxies []*net.IPNet) *RateLimiter {
	return &RateLimiter{
		client:         client,
		enabled:        enabled,
		trustedProxies: trustedProxies,
	}
}

// ParseTrustedProxies transforme une liste CSV d'IP/CIDR en réseaux. Les IP
// nues sont converties en /32 (IPv4) ou /128 (IPv6).
func ParseTrustedProxies(raw string) []*net.IPNet {
	var nets []*net.IPNet
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			if ip := net.ParseIP(part); ip != nil {
				if ip.To4() != nil {
					part += "/32"
				} else {
					part += "/128"
				}
			}
		}
		if _, n, err := net.ParseCIDR(part); err == nil {
			nets = append(nets, n)
		} else {
			log.Printf("[ratelimit] ignored TRUSTED_PROXIES entry (invalid): %q", part)
		}
	}
	return nets
}

// isTrustedProxy indique si ip appartient à un des réseaux de confiance.
func isTrustedProxy(ip net.IP, trusted []*net.IPNet) bool {
	for _, n := range trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// getIP retourne l'IP client. Le X-Forwarded-For n'est lu que si la connexion
// provient d'un proxy de confiance, sinon on se base sur l'IP distante réelle
// (protection contre l'IP spoofing).
func getIP(r *http.Request, trusted []*net.IPNet) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remoteIP := net.ParseIP(host)

	if remoteIP != nil && isTrustedProxy(remoteIP, trusted) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			// Parcours de droite à gauche : on retourne la première IP qui
			// n'est pas elle-même un proxy de confiance (= vrai client).
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				candidate := strings.TrimSpace(parts[i])
				if ip := net.ParseIP(candidate); ip != nil && !isTrustedProxy(ip, trusted) {
					return candidate
				}
			}
		}
	}
	return host
}

// ClientIP retourne l'IP du client, que la limitation de débit soit active ou non.
func (rl *RateLimiter) ClientIP(r *http.Request) string {
	return getIP(r, rl.trustedProxies)
}

// statusRecorder est un wrapper autour de http.ResponseWriter pour capturer le
// code de statut renvoyé par le handler.
type statusRecorder struct {
	http.ResponseWriter
	statusCode int
}

func (rec *statusRecorder) WriteHeader(code int) {
	rec.statusCode = code
	rec.ResponseWriter.WriteHeader(code)
}

// writeTooMany écrit une réponse 429 JSON avec un header Retry-After.
func writeTooMany(w http.ResponseWriter, retryAfterSeconds int, msg string) {
	w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfterSeconds))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": apierror.ErrRateLimited})
}

func writeRateExceeded(w http.ResponseWriter, retryAfterSeconds int) {
	writeTooMany(w, retryAfterSeconds, "Rate limit exceeded. Please wait a moment.")
}

// rateExceeded compte une requête sur la clé et indique si elle dépasse la
// fenêtre de débit, avec le nombre de secondes à attendre. Une erreur Redis
// laisse passer la requête (fail-open).
func (rl *RateLimiter) rateExceeded(ctx context.Context, key string) (retryAfterSeconds int, exceeded bool) {
	count, err := rl.client.Incr(ctx, key).Result()
	if err != nil {
		return 0, false
	}
	if count == 1 {
		rl.client.Expire(ctx, key, rateWindow)
	}
	if count <= rateMaxInWindow {
		return 0, false
	}

	ttl, err := rl.client.PTTL(ctx, key).Result()
	if err == nil && ttl > 0 {
		return int(math.Ceil(ttl.Seconds())), true
	}
	// Si l'Expire initial a échoué (requête annulée entre les deux commandes), la
	// clé n'expirerait jamais et bloquerait l'appelant définitivement.
	if err == nil && ttl < 0 {
		rl.client.Expire(ctx, key, rateWindow)
	}
	return int(rateWindow.Seconds()), true
}

// apiTokenRateExceeded applique la fenêtre de débit à un token d'accès personnel.
// La clé est l'identifiant du token : ni les autres tokens, ni les sessions, ni
// les autres clients de la même IP ne sont touchés.
func (rl *RateLimiter) apiTokenRateExceeded(ctx context.Context, tokenID int) (retryAfterSeconds int, exceeded bool) {
	if !rl.enabled || rl.client == nil {
		return 0, false
	}
	return rl.rateExceeded(ctx, fmt.Sprintf("ratelimit:pat:%d", tokenID))
}

// LimitRequests applique la seule fenêtre de débit, comptée à part sous name. Pour une route
// qui n'authentifie personne : ses requêtes ne réduisent pas les essais de connexion des
// autres personnes derrière la même IP.
func (rl *RateLimiter) LimitRequests(name string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rl.enabled && rl.client != nil {
			key := "ratelimit:rate:" + name + ":" + getIP(r, rl.trustedProxies)
			if retryAfter, exceeded := rl.rateExceeded(r.Context(), key); exceeded {
				writeRateExceeded(w, retryAfter)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// LimitMiddleware applique la limitation de débit et la protection brute-force.
func (rl *RateLimiter) LimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rl.enabled || rl.client == nil {
			next.ServeHTTP(w, r)
			return
		}

		ctx := r.Context()
		ip := getIP(r, rl.trustedProxies)
		blockKey := "ratelimit:block:" + ip
		failKey := "ratelimit:fail:" + ip
		rateKey := "ratelimit:rate:" + ip

		// 1. Blocage brute-force actif ?
		if ttl, err := rl.client.PTTL(ctx, blockKey).Result(); err == nil && ttl > 0 {
			retry := int(math.Ceil(ttl.Seconds()))
			writeTooMany(w, retry, fmt.Sprintf("Too many failed attempts. Please try again in %ds.", retry))
			return
		}

		// 2. Fenêtre de débit (fail-open en cas d'erreur Redis).
		if retryAfter, exceeded := rl.rateExceeded(ctx, rateKey); exceeded {
			writeRateExceeded(w, retryAfter)
			return
		}

		// 3. Exécution du handler + suivi des échecs.
		rec := &statusRecorder{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(rec, r)

		switch rec.statusCode {
		case http.StatusUnauthorized:
			failures, _ := rl.client.Incr(ctx, failKey).Result()
			rl.client.Expire(ctx, failKey, failTTL)
			log.Printf("[Warning] Failed login attempt %d from IP: %s", failures, ip)

			var blockDuration time.Duration
			switch {
			case failures >= 15:
				blockDuration = 15 * time.Minute
			case failures >= 10:
				blockDuration = 5 * time.Minute
			case failures >= 5:
				blockDuration = 1 * time.Minute
			}

			if blockDuration > 0 {
				rl.client.Set(ctx, blockKey, "1", blockDuration)
				log.Printf("[Alert] Blocking IP %s for %v due to repeated failures", ip, blockDuration)
			}

		case http.StatusOK:
			rl.client.Del(ctx, failKey, blockKey)
		}
	})
}
