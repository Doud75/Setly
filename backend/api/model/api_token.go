package model

import (
	"slices"
	"strings"
	"time"
)

const (
	ScopeSongsRead       = "songs:read"
	ScopeSongsWrite      = "songs:write"
	ScopeSetlistsRead    = "setlists:read"
	ScopeSetlistsWrite   = "setlists:write"
	ScopeBandsRead       = "bands:read"
	ScopeInterludesRead  = "interludes:read"
	ScopeInterludesWrite = "interludes:write"
)

// APITokenScopes liste tous les scopes qu'un token peut porter.
var APITokenScopes = []string{
	ScopeSongsRead,
	ScopeSongsWrite,
	ScopeSetlistsRead,
	ScopeSetlistsWrite,
	ScopeBandsRead,
	ScopeInterludesRead,
	ScopeInterludesWrite,
}

type APIToken struct {
	ID         int        `json:"id"`
	UserID     int        `json:"-"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
}

// HasScope indique si le token couvre le scope demandé. L'écriture sur un
// domaine implique la lecture de ce même domaine, et rien d'autre.
func (t APIToken) HasScope(required string) bool {
	if slices.Contains(t.Scopes, required) {
		return true
	}
	domain, isRead := strings.CutSuffix(required, ":read")
	return isRead && slices.Contains(t.Scopes, domain+":write")
}
