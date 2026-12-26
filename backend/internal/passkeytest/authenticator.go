// Package passkeytest fournit aux tests un authentificateur logiciel : il signe de vraies
// réponses WebAuthn, que la bibliothèque du serveur vérifie sans être simulée.
package passkeytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
)

// Indicateurs signés par l'appareil.
const (
	UserPresent    byte = 0x01
	UserVerified   byte = 0x04
	BackupEligible byte = 0x08
	BackupState    byte = 0x10
	attested       byte = 0x40
)

// Authenticator joue l'appareil et le navigateur. Les champs publics se modifient entre deux
// réponses, pour en produire que le serveur doit refuser.
type Authenticator struct {
	// Origin est l'adresse du site que le navigateur a constatée.
	Origin string
	// RPID remplace le domaine demandé par le serveur, s'il n'est pas vide.
	RPID string
	// CeremonyType remplace le type de la demande, s'il n'est pas vide.
	CeremonyType string
	CrossOrigin  bool
	Flags        byte
	SignCount    uint32
	Transports   []string
	// Extensions : résultats que le navigateur renvoie sans qu'on les lui demande.
	Extensions map[string]any

	CredentialID []byte
	UserHandle   []byte

	t   testing.TB
	key *ecdsa.PrivateKey
}

// Request est la demande du serveur, telle que le navigateur la lit.
type Request struct {
	Challenge string `json:"challenge"`
	RPID      string `json:"rpId"`
	RP        struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"rp"`
	User struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"user"`
	UserVerification       string `json:"userVerification"`
	Timeout                int    `json:"timeout"`
	AuthenticatorSelection struct {
		ResidentKey        string `json:"residentKey"`
		RequireResidentKey bool   `json:"requireResidentKey"`
		UserVerification   string `json:"userVerification"`
	} `json:"authenticatorSelection"`
	ExcludeCredentials []struct {
		ID string `json:"id"`
	} `json:"excludeCredentials"`
	AllowCredentials []any `json:"allowCredentials"`
}

// New crée un appareil avec sa propre clé. L'utilisateur y est toujours vérifié.
func New(t testing.TB, origin string) *Authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	rand.Read(id)
	return &Authenticator{
		Origin: origin, Flags: UserPresent | UserVerified, SignCount: 1, Transports: []string{"internal", "hybrid"},
		CredentialID: id, t: t, key: key,
	}
}

// Parse lit une demande sous sa forme JSON, comme le navigateur.
func Parse(t testing.TB, options any) Request {
	t.Helper()
	raw, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	var request Request
	if err := json.Unmarshal(raw, &request); err != nil {
		t.Fatal(err)
	}
	return request
}

// Create répond à une demande d'ajout et retient l'identifiant du compte.
func (a *Authenticator) Create(options any) json.RawMessage {
	a.t.Helper()
	request := Parse(a.t, options)
	a.UserHandle = a.decode(request.User.ID)

	point, err := a.key.PublicKey.Bytes() // 0x04, X, Y
	if err != nil {
		a.t.Fatal(err)
	}
	publicKey := a.cbor(map[int]any{1: 2, 3: -7, -1: 1, -2: point[1:33], -3: point[33:]})
	authData := a.authData(request.RP.ID, attested)
	authData = append(authData, make([]byte, 16)...) // AAGUID
	authData = binary.BigEndian.AppendUint16(authData, uint16(len(a.CredentialID)))
	authData = append(append(authData, a.CredentialID...), publicKey...)

	return a.response(map[string]any{
		"clientDataJSON":    encode(a.clientData("webauthn.create", request.Challenge)),
		"attestationObject": encode(a.cbor(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": authData})),
		"transports":        a.Transports,
	})
}

// Get répond à une demande de connexion avec la passkey de l'appareil.
func (a *Authenticator) Get(options any) json.RawMessage {
	a.t.Helper()
	request := Parse(a.t, options)
	clientData := a.clientData("webauthn.get", request.Challenge)
	authData := a.authData(request.RPID, 0)
	clientDataHash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(append([]byte{}, authData...), clientDataHash[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		a.t.Fatal(err)
	}
	return a.response(map[string]any{
		"clientDataJSON":    encode(clientData),
		"authenticatorData": encode(authData),
		"signature":         encode(signature),
		"userHandle":        encode(a.UserHandle),
	})
}

func (a *Authenticator) response(response map[string]any) json.RawMessage {
	extensions := a.Extensions
	if extensions == nil {
		extensions = map[string]any{}
	}
	raw, err := json.Marshal(map[string]any{
		"id": encode(a.CredentialID), "rawId": encode(a.CredentialID), "type": "public-key",
		"response": response, "clientExtensionResults": extensions, "authenticatorAttachment": "platform",
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return raw
}

func (a *Authenticator) clientData(ceremony, challenge string) []byte {
	if a.CeremonyType != "" {
		ceremony = a.CeremonyType
	}
	raw, err := json.Marshal(map[string]any{
		"type": ceremony, "challenge": challenge, "origin": a.Origin, "crossOrigin": a.CrossOrigin,
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return raw
}

func (a *Authenticator) authData(rpID string, extraFlags byte) []byte {
	if a.RPID != "" {
		rpID = a.RPID
	}
	hash := sha256.Sum256([]byte(rpID))
	return binary.BigEndian.AppendUint32(append(hash[:], a.Flags|extraFlags), a.SignCount)
}

func (a *Authenticator) cbor(value any) []byte {
	raw, err := webauthncbor.Marshal(value)
	if err != nil {
		a.t.Fatal(err)
	}
	return raw
}

func (a *Authenticator) decode(value string) []byte {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		a.t.Fatal(err)
	}
	return raw
}

func encode(value []byte) string { return base64.RawURLEncoding.EncodeToString(value) }
