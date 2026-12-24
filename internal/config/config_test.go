package config

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, file string, args ...string) (Config, error) {
	t.Helper()
	t.Setenv(EnvConfigPath, "")
	if file != "" {
		path := filepath.Join(t.TempDir(), "letterati.toml")
		if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append([]string{"-config", path}, args...)
	}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	f := Bind(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return f.Load()
}

// storage is a storage's URL, of some host.
func storage(host string) string { return "http://k:" + "s@" + host + "/b" }

var both = "[database]\nurl = \"postgres://file/db\"\n[storage]\nurl = \"" + storage("file") + "\"\n"

func TestFlagsWinOverTheFileAndTheFileOverDefaults(t *testing.T) {
	cfg, err := load(t, both, "-listen", "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.URL != "postgres://file/db" || cfg.Server.Listen != "127.0.0.1:1" || cfg.Storage.URL != storage("file") || cfg.Storage.MaxFileMB != 1024 {
		t.Errorf("got %+v", cfg)
	}
	cfg, err = load(t, both, "-database-url", "postgres://flag/db", "-storage-url", storage("flag"), "-max-file-mb", "7")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.URL != "postgres://flag/db" || cfg.Server.Listen != Default().Server.Listen || cfg.Storage.URL != storage("flag") || cfg.Storage.MaxFileMB != 7 {
		t.Errorf("got %+v", cfg)
	}
}

func TestRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		args []string
		want string
	}{
		"unknown key":  {"[server]\nlisen = \"x\"\n", nil, "server.lisen"},
		"no database":  {"", nil, "database.url is required"},
		"bad listener": {both, []string{"-listen", "7880"}, "server.listen"},
		"no storage":   {"", []string{"-database-url", "postgres://h/d"}, "storage.url is required"},
		"no bucket":    {both, []string{"-storage-url", "http://k:s@h"}, "storage.url"},
		"no Lark":      {both, []string{"-lark-api", "example.org"}, "lark.api"},
		"no size":      {both, []string{"-max-file-mb", "0"}, "storage.max_file_mb"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := load(t, tc.file, tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestABadURLIsNotPrinted(t *testing.T) {
	if _, err := load(t, both, "-storage-url", "http://k:hunter2@h"); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v", err)
	}
	_, err := load(t, "", "-database-url", "user:hunter2@host/db")
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v", err)
	}
}
