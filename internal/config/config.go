// Package config loads the core's configuration from a TOML file and command
// line flags. Flags win over the file; the file wins over defaults.
//
// Secrets that belong to the product, such as API keys, never go here: they
// are entered in the Web UI and stored encrypted.
package config

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// EnvConfigPath names the environment variable that points at the config file
// when -config is not given. The container image sets it.
const EnvConfigPath = "LETTERATI_CONFIG"

// Config is the whole configuration.
type Config struct {
	Server   Server   `toml:"server"`
	Database Database `toml:"database"`
	Secrets  Secrets  `toml:"secrets"`
	Telegram Telegram `toml:"telegram"`
}

// Server configures the HTTP listener for the Web UI and its API.
type Server struct {
	// Listen is the address to listen on. It defaults to loopback only.
	Listen string `toml:"listen"`
}

// Database configures the Postgres connection.
type Database struct {
	URL string `toml:"url"`
}

// Secrets configures how what is entered in the Web UI is kept.
type Secrets struct {
	// KeyFile holds the key that encrypts it. It is made on the first start.
	// Keep it apart from copies of the database.
	KeyFile string `toml:"key_file"`
}

// Telegram configures how bots reach Telegram.
type Telegram struct {
	// API is where the Bot API answers. Another address than Telegram's own is a
	// Bot API server that somebody runs themselves; it is told the bots' tokens.
	API string `toml:"api"`
}

// Default returns the configuration used when nothing overrides it.
func Default() Config {
	return Config{Server: Server{Listen: "127.0.0.1:7880"}, Secrets: Secrets{KeyFile: "letterati.key"}, Telegram: Telegram{API: "https://api.telegram.org"}}
}

// Flags binds the config flags to a flag set. Call Load after parsing.
type Flags struct {
	fs         *flag.FlagSet
	configPath string
	listen     string
	dbURL      string
	keyFile    string
	telegram   string
}

// Bind registers the shared flags on fs.
func Bind(fs *flag.FlagSet) *Flags {
	f := &Flags{fs: fs}
	fs.StringVar(&f.configPath, "config", "", "path to the TOML config file (default $"+EnvConfigPath+")")
	fs.StringVar(&f.dbURL, "database-url", "", "Postgres connection URL")
	fs.StringVar(&f.listen, "listen", "", "address to listen on (default 127.0.0.1:7880)")
	fs.StringVar(&f.keyFile, "key-file", "", "file with the encryption key (default letterati.key)")
	fs.StringVar(&f.telegram, "telegram-api", "", "address of the Telegram Bot API (default https://api.telegram.org)")
	return f
}

// Load reads the config file, if any, and applies the flags that were set.
func (f *Flags) Load() (Config, error) {
	cfg := Default()
	path := f.configPath
	if path == "" {
		path = os.Getenv(EnvConfigPath)
	}
	if path != "" {
		md, err := toml.DecodeFile(path, &cfg)
		if err != nil {
			return Config{}, fmt.Errorf("read config %s: %w", path, err)
		}
		// A misspelt key would otherwise silently leave its default in place.
		if undecoded := md.Undecoded(); len(undecoded) > 0 {
			keys := make([]string, len(undecoded))
			for i, k := range undecoded {
				keys[i] = k.String()
			}
			return Config{}, fmt.Errorf("read config %s: unknown keys: %s", path, strings.Join(keys, ", "))
		}
	}
	f.fs.Visit(func(fl *flag.Flag) {
		switch fl.Name {
		case "listen":
			cfg.Server.Listen = f.listen
		case "database-url":
			cfg.Database.URL = f.dbURL
		case "key-file":
			cfg.Secrets.KeyFile = f.keyFile
		case "telegram-api":
			cfg.Telegram.API = f.telegram
		}
	})
	return cfg, cfg.Validate()
}

// Validate reports every field that cannot work.
func (c Config) Validate() error {
	var errs []error
	if c.Database.URL == "" {
		errs = append(errs, errors.New("database.url is required (or -database-url)"))
	} else if u, err := url.Parse(c.Database.URL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		// The URL holds a password: never print it, nor url.Parse's error.
		errs = append(errs, errors.New("database.url must be a postgres:// URL"))
	}
	if _, _, err := net.SplitHostPort(c.Server.Listen); err != nil {
		errs = append(errs, fmt.Errorf("server.listen: %w", err))
	}
	if u, err := url.Parse(c.Telegram.API); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		errs = append(errs, errors.New("telegram.api must be an http:// or https:// URL"))
	}
	return errors.Join(errs...)
}
