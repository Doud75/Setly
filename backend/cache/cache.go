package cache

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrUnavailable signale que Redis est absent ou injoignable.
var ErrUnavailable = errors.New("redis unavailable")

func NewClient(redisURL string) *redis.Client {
	if redisURL == "" {
		log.Println("[cache] REDIS_URL not set — Redis cache disabled (fail-safe mode).")
		return nil
	}

	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		log.Printf("[cache] invalid Redis URL (%s) — cache disabled: %v\n", redisURL, err)
		return nil
	}

	client := redis.NewClient(opts)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		log.Printf("[cache] cannot reach Redis — cache disabled: %v\n", err)
		client.Close()
		return nil
	}

	log.Println("[cache] Redis connection established ✓")
	return client
}

func SongKey(bandID int) string {
	return fmt.Sprintf("band:%d:songs", bandID)
}

func ProfileKey(userID int, bandID int) string {
	return fmt.Sprintf("user:%d:band:%d:profile", userID, bandID)
}

func SetlistKey(bandID int) string {
	return fmt.Sprintf("band:%d:setlists", bandID)
}

// SetlistDetailKey is the cache key for a single setlist's full details
// (setlist + its items). GetDetails is not cached yet; this key and the
// invalidations in AddItem/UpdateItem/DeleteItem/UpdateOrder are prepared so
// caching GetDetails later requires no extra wiring.
func SetlistDetailKey(setlistID int) string {
	return fmt.Sprintf("setlist:%d:details", setlistID)
}

func Get(ctx context.Context, client *redis.Client, key string) (string, bool) {
	if client == nil {
		return "", false
	}
	val, err := client.Get(ctx, key).Result()
	if err != nil {
		return "", false
	}
	return val, true
}

func Set(ctx context.Context, client *redis.Client, key string, value string, ttl time.Duration) {
	if client == nil {
		return
	}
	if err := client.Set(ctx, key, value, ttl).Err(); err != nil {
		log.Printf("[cache] error writing key %s: %v\n", key, err)
	}
}

func Delete(ctx context.Context, client *redis.Client, key string) {
	if client == nil {
		return
	}
	if err := client.Del(ctx, key).Err(); err != nil {
		log.Printf("[cache] error deleting key %s: %v\n", key, err)
	}
}

// Store, Peek, Take et Count servent quand une panne ne doit pas passer inaperçue
// (états OAuth, tokens à usage unique, essais de mot de passe). Contrairement à Get, Set et Delete, elles
// remontent les pannes de Redis, sous la forme ErrUnavailable.

func Store(ctx context.Context, client *redis.Client, key string, value string, ttl time.Duration) error {
	if client == nil {
		return ErrUnavailable
	}
	if err := client.Set(ctx, key, value, ttl).Err(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

// Peek lit une valeur sans la consommer.
func Peek(ctx context.Context, client *redis.Client, key string) (value string, found bool, err error) {
	if client == nil {
		return "", false, ErrUnavailable
	}
	return strictResult(client.Get(ctx, key))
}

// Take lit et supprime une valeur de façon atomique : un seul appelant l'obtient.
func Take(ctx context.Context, client *redis.Client, key string) (value string, found bool, err error) {
	if client == nil {
		return "", false, ErrUnavailable
	}
	return strictResult(client.GetDel(ctx, key))
}

func strictResult(cmd *redis.StringCmd) (string, bool, error) {
	value, err := cmd.Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return value, true, nil
}

// Count ajoute un à un compteur qui expire ttl après son premier incrément, et
// retourne sa nouvelle valeur.
func Count(ctx context.Context, client *redis.Client, key string, ttl time.Duration) (int64, error) {
	if client == nil {
		return 0, ErrUnavailable
	}
	var count *redis.IntCmd
	// Dans une même transaction : un compteur ne peut pas rester sans expiration.
	_, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.SetNX(ctx, key, 0, ttl)
		count = pipe.Incr(ctx, key)
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return count.Val(), nil
}
