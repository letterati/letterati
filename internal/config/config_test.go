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

func TestTheDomainOfLinks(t *testing.T) {
	cfg, err := load(t, "[server]\npublic_url = \"https://letterati.example/\"\nforward_url = \"https://links.letterati.example\"\n"+both)
	if err != nil || cfg.Server.ForwardURL != "https://links.letterati.example" || cfg.Server.PublicURL != "https://letterati.example/" {
		t.Errorf("got %+v, %v", cfg.Server, err)
	}
}

func TestRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		args []string
		want string
	}{
		"unknown key":                 {"[server]\nlisen = \"x\"\n", nil, "server.lisen"},
		"no database":                 {"", nil, "database.url is required"},
		"bad listener":                {both, []string{"-listen", "7880"}, "server.listen"},
		"no way to sign in at links":  {both, []string{"-forward-url", "https://links.example"}, "server.public_url is required"},
		"links beside the Web UI":     {both, []string{"-forward-url", "https://l.example", "-public-url", "https://l.example"}, "neither be the domain"},
		"the Web UI among the links":  {both, []string{"-forward-url", "https://l.example", "-public-url", "https://A.L.example:8"}, "neither be the domain"},
		"links below a path":          {both, []string{"-forward-url", "https://l.example/x", "-public-url", "https://b.example"}, "server.forward_url must be like"},
		"links below an address":      {both, []string{"-forward-url", "http://127.0.0.1", "-public-url", "https://b.example"}, "must name a domain"},
		"a Web UI that is no address": {both, []string{"-public-url", "letterati.example"}, "server.public_url must be like"},
		"no storage":                  {"", []string{"-database-url", "postgres://h/d"}, "storage.url is required"},
		"no bucket":                   {both, []string{"-storage-url", "http://k:s@h"}, "storage.url"},
		"no Kibotos":                  {both, []string{"-kibotos-api", "example.org"}, "kibotos.api"},
		"no Lark":                     {both, []string{"-lark-api", "example.org"}, "lark.api"},
		"no list of models":           {both, []string{"-model-catalog", "example.org"}, "models.catalog"},
		"no size":                     {both, []string{"-max-file-mb", "0"}, "storage.max_file_mb"},
		"no image":                    {both, []string{"-machine-image", ""}, "machines.image"},
		"no memory":                   {both + "[machines]\nmemory_gb = 0\n", nil, "machines.memory_gb"},
		"bad name":                    {both, []string{"-machine-name", "a/b"}, "machines.name"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := load(t, tc.file, tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

// The keeper needs none of what the core cannot do without.
func TestTheKeeperReadsItsPartAlone(t *testing.T) {
	t.Setenv(EnvConfigPath, "")
	for file, want := range map[string]string{
		"": "machines.keeper is required",
		"[machines]\nkeeper = \"s\"\nname = \"\"": "machines.name",
		"[machines]\nkeeper = \"s\"":              "",
	} {
		path := filepath.Join(t.TempDir(), "letterati.toml")
		if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		f := Bind(fs)
		if err := fs.Parse([]string{"-config", path, "-machine-memory-gb", "2"}); err != nil {
			t.Fatal(err)
		}
		m, err := f.LoadMachines()
		if want != "" {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%q: %v", file, err)
			}
			continue
		}
		if d := Default().Machines; err != nil || m != (Machines{Keeper: "s", Docker: d.Docker, Image: d.Image, MemoryGB: 2, Name: d.Name}) {
			t.Errorf("got %+v, %v", m, err)
		}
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
