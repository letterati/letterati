package vault_test

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/letterati/letterati/internal/vault"
)

func open(t *testing.T, path string) *vault.Vault {
	t.Helper()
	v, err := vault.Open(path, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTheKeyFileIsMadeOnceAndIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "key")
	sealed := open(t, path).Seal("a", []byte("secret"))
	if bytes.Contains(sealed, []byte("secret")) {
		t.Error("sealed in the clear")
	}
	if got, err := open(t, path).Open("a", sealed); err != nil || string(got) != "secret" {
		t.Errorf("after a restart: %q %v", got, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o400 {
		t.Errorf("mode %v %v", info.Mode(), err)
	}
}

func TestOnlyTheSameNameAndKeyOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	v := open(t, path)
	sealed := v.Seal("a", []byte("secret"))
	if _, err := v.Open("b", sealed); !errors.Is(err, vault.ErrSealed) {
		t.Errorf("another name: %v", err)
	}
	if _, err := open(t, path+"2").Open("a", sealed); !errors.Is(err, vault.ErrSealed) {
		t.Errorf("another key: %v", err)
	}
	if _, err := v.Open("a", nil); !errors.Is(err, vault.ErrSealed) {
		t.Errorf("nothing at all: %v", err)
	}
}

func TestADamagedKeyFileIsNotReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte("too short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := vault.Open(path, slog.New(slog.DiscardHandler)); err == nil {
		t.Error("opened")
	}
}
