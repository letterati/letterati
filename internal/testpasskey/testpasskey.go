// Package testpasskey makes a passkey and signs with it, as a browser and a password
// manager do together.
package testpasskey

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

// Key is a passkey, and what is said when it is used.
type Key struct {
	// Origin is that of the page that asks, and Framed that it is in a frame of
	// another site.
	Origin string
	Framed bool
	// Unverified is that nobody asked who the user is.
	Unverified bool
	// Counter is how often it was used; 0 of one that is kept in sync.
	Counter uint32

	id   []byte
	key  *ecdsa.PrivateKey
	user string
}

const idLength = 16

// New returns one for a page at origin.
func New(t *testing.T, origin string) *Key {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k := &Key{Origin: origin, id: make([]byte, idLength), key: key}
	_, _ = rand.Read(k.id) // never fails
	return k
}

// Create answers navigator.credentials.create.
func (k *Key) Create(t *testing.T, options []byte) string {
	t.Helper()
	var o struct {
		Challenge string
		RP        struct{ ID string }
		User      struct{ ID string }
	}
	if err := json.Unmarshal(options, &o); err != nil {
		t.Fatal(err)
	}
	k.user = o.User.ID
	point, err := k.key.PublicKey.Bytes() // 4, x and y
	if err != nil {
		t.Fatal(err)
	}
	// What keeps it, which is nothing known, and how long its id is.
	about := binary.BigEndian.AppendUint16(make([]byte, 16), idLength)
	about = append(append(about, k.id...), cbor(t, map[int]any{1: 2, 3: -7, -1: 1, -2: point[1:33], -3: point[33:]})...)
	return k.answer(t, map[string]any{
		"clientDataJSON":    encoded(k.client(t, "webauthn.create", o.Challenge)),
		"attestationObject": encoded(cbor(t, map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": k.data(o.RP.ID, about)})),
	})
}

// Get answers navigator.credentials.get.
func (k *Key) Get(t *testing.T, options []byte) string {
	t.Helper()
	var o struct{ Challenge, RPID string }
	if err := json.Unmarshal(options, &o); err != nil {
		t.Fatal(err)
	}
	client, data := k.client(t, "webauthn.get", o.Challenge), k.data(o.RPID, nil)
	sum := sha256.Sum256(client)
	signed := sha256.Sum256(append(append([]byte{}, data...), sum[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, k.key, signed[:])
	if err != nil {
		t.Fatal(err)
	}
	return k.answer(t, map[string]any{
		"clientDataJSON": encoded(client), "authenticatorData": encoded(data), "signature": encoded(signature), "userHandle": k.user,
	})
}

func (k *Key) client(t *testing.T, what, challenge string) []byte {
	return written(t, map[string]any{"type": what, "challenge": challenge, "origin": k.Origin, "crossOrigin": k.Framed})
}

func (k *Key) data(host string, about []byte) []byte {
	sum := sha256.Sum256([]byte(host))
	flags := byte(0x01) // somebody is there
	if !k.Unverified {
		flags |= 0x04
	}
	if about != nil {
		flags |= 0x40
	}
	return append(binary.BigEndian.AppendUint32(append(sum[:], flags), k.Counter), about...)
}

func (k *Key) answer(t *testing.T, response map[string]any) string {
	return string(written(t, map[string]any{
		"id": encoded(k.id), "rawId": encoded(k.id), "type": "public-key", "response": response, "clientExtensionResults": map[string]any{},
	}))
}

func encoded(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func written(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func cbor(t *testing.T, v any) []byte {
	t.Helper()
	b, err := webauthncbor.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
