// Package vault encrypts what must not be readable in the database, such as
// API keys. The key lies in a file beside it, so a copy of the database alone
// gives nothing away.
//
// Everything sealed can be entered again. That is why a lost key file is not
// an error: a new one is made, what the old one sealed no longer opens, and
// the Web UI asks for it again.
package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

const keySize = 32

// ErrSealed means that a value was sealed with another key, under another
// name, or was changed since.
var ErrSealed = errors.New("sealed with another key, or damaged")

// Vault seals and opens values.
type Vault struct{ aead cipher.AEAD }

// Open reads the key file, or makes it when there is none. The file holds 32
// bytes in base64, so `openssl rand -base64 32` makes one as well.
func Open(path string, log *slog.Logger) (*Vault, error) {
	text, err := os.ReadFile(path) //nolint:gosec // the path is the operator's
	if errors.Is(err, fs.ErrNotExist) {
		if text, err = create(path); err == nil {
			log.Info("made a new encryption key", "file", path)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("the encryption key: %w", err)
	}
	key, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(text)))
	if err != nil || len(key) != keySize {
		return nil, fmt.Errorf("%s does not hold %d bytes in base64", path, keySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Vault{aead}, nil
}

func create(path string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, keySize)
	_, _ = rand.Read(key) // never fails
	text := []byte(base64.StdEncoding.EncodeToString(key) + "\n")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400) //nolint:gosec // as above
	if err != nil {
		return nil, err
	}
	_, err = f.Write(text)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	return text, nil
}

// Seal encrypts value. It opens only under the same name, so one row's value
// is worth nothing in another.
func (v *Vault) Seal(name string, value []byte) []byte {
	return v.aead.Seal(nil, nil, value, []byte(name)) //nolint:gosec // this AEAD makes its own nonce
}

// Open decrypts what Seal returned for name.
func (v *Vault) Open(name string, sealed []byte) ([]byte, error) {
	value, err := v.aead.Open(nil, nil, sealed, []byte(name)) //nolint:gosec // and finds it again
	if err != nil {
		return nil, ErrSealed
	}
	return value, nil
}
