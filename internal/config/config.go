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
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/letterati/letterati/internal/files"
)

// EnvConfigPath names the environment variable that points at the config file
// when -config is not given. The container image sets it.
const EnvConfigPath = "LETTERATI_CONFIG"

// Config is the whole configuration.
type Config struct {
	Server   Server   `toml:"server"`
	Database Database `toml:"database"`
	Storage  Storage  `toml:"storage"`
	Secrets  Secrets  `toml:"secrets"`
	Telegram Telegram `toml:"telegram"`
	Lark     Lark     `toml:"lark"`
	Kibotos  Kibotos  `toml:"kibotos"`
	Models   Models   `toml:"models"`
	Machines Machines `toml:"machines"`
}

// Server configures the HTTP listener for the Web UI and its API.
type Server struct {
	// Listen is the address to listen on. It defaults to loopback only.
	Listen string `toml:"listen"`
	// PublicURL is where the user's browser finds the Web UI, for the links that agents
	// send to messaging platforms. Passkeys work there alone. It is needed with ForwardURL.
	PublicURL string `toml:"public_url"`
	// ForwardURL is that of a domain for the links of port forwards: each is a
	// subdomain of it, and all of them have to lead to Listen. Without it there are no
	// port forwards.
	ForwardURL string `toml:"forward_url"`
}

// Database configures the Postgres connection.
type Database struct {
	URL string `toml:"url"`
}

// Storage configures where the files of the conversations are kept.
type Storage struct {
	// URL is that of an object storage that speaks S3, with the keys in front of
	// the host as a database's URL has them, the bucket behind it and the region
	// where it matters: https://key:secret@host/bucket?region=eu-west-1. A sign in
	// a key that a URL uses itself is written as %2F and so on. The core makes the
	// bucket when there is none.
	URL string `toml:"url"`
	// MaxFileMB is the size of the biggest file taken, in megabytes of 1024
	// times 1024 bytes.
	MaxFileMB int64 `toml:"max_file_mb"`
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

// Kibotos configures how Kibotos Cloud is reached. The API key is entered in the Web
// UI.
type Kibotos struct {
	// API is the address of its API; another one can stand in for it.
	API string `toml:"api"`
}

// Lark configures how bots reach Lark, which is Feishu in China.
type Lark struct {
	// API is something that stands in for all of their hosts, and is asked with the
	// name of the host first in the path. It is told the bots' secrets. Empty asks
	// the hosts themselves.
	API string `toml:"api"`
}

// Models configures what is known of models beside what their providers say.
type Models struct {
	// Catalog is where the public list of models.dev is, which is read once a day for the
	// efforts that models take. Nothing is said there of the models in use. Empty reads none.
	Catalog string `toml:"catalog"`
}

// Machines configures the containers that can be Spaces, on the Docker of this
// machine. The core reads only where the keeper listens; the keeper, a process
// of its own that alone has Docker, reads the rest (internal/keeper).
type Machines struct {
	// Keeper is the socket at which the core asks the keeper. When it is empty
	// there are no such containers.
	Keeper string `toml:"keeper"`
	// Docker is the socket of Docker itself. Whoever can open it has this whole
	// machine.
	Docker string `toml:"docker"`
	// Image is what the containers are made from.
	Image string `toml:"image"`
	// MemoryGB is how much memory one may use, in GB of 1024 MB.
	MemoryGB int64 `toml:"memory_gb"`
	// Name begins the names of the containers, and tells them from those of
	// another Letterati on the same Docker.
	Name string `toml:"name"`
}

// Default returns the configuration used when nothing overrides it.
func Default() Config {
	return Config{Server: Server{Listen: "127.0.0.1:7880"}, Storage: Storage{MaxFileMB: 1024}, Secrets: Secrets{KeyFile: "letterati.key"}, Telegram: Telegram{API: "https://api.telegram.org"}, Kibotos: Kibotos{API: "https://api.kibo.to/v1"}, Models: Models{Catalog: "https://models.dev/api.json"},
		Machines: Machines{Docker: "/var/run/docker.sock", Image: "ghcr.io/letterati/machine:latest", MemoryGB: 4, Name: "letterati-machine"}}
}

// Flags binds the config flags to a flag set. Call Load after parsing.
type Flags struct {
	fs         *flag.FlagSet
	configPath string
	listen     string
	publicURL  string
	forwardURL string
	dbURL      string
	storageURL string
	maxFileMB  int64
	keyFile    string
	telegram   string
	lark       string
	kibotos    string
	catalog    string
	machines   Machines
}

// Bind registers the shared flags on fs.
func Bind(fs *flag.FlagSet) *Flags {
	f := &Flags{fs: fs}
	fs.StringVar(&f.configPath, "config", "", "path to the TOML config file (default $"+EnvConfigPath+")")
	fs.StringVar(&f.dbURL, "database-url", "", "Postgres connection URL")
	fs.StringVar(&f.storageURL, "storage-url", "", "URL of the S3 storage for files, http://key:secret@host/bucket")
	fs.Int64Var(&f.maxFileMB, "max-file-mb", 0, "size of the biggest file taken, in MB (default 1024)")
	fs.StringVar(&f.listen, "listen", "", "address to listen on (default 127.0.0.1:7880)")
	fs.StringVar(&f.publicURL, "public-url", "", "URL of the Web UI in the browser; needed with -forward-url")
	fs.StringVar(&f.forwardURL, "forward-url", "", "URL of the domain whose subdomains are the links of port forwards (default none: there are no port forwards)")
	fs.StringVar(&f.keyFile, "key-file", "", "file with the encryption key (default letterati.key)")
	fs.StringVar(&f.telegram, "telegram-api", "", "address of the Telegram Bot API (default https://api.telegram.org)")
	fs.StringVar(&f.kibotos, "kibotos-api", "", "address of the API of Kibotos Cloud (default https://api.kibo.to/v1)")
	fs.StringVar(&f.lark, "lark-api", "", "address that stands in for the hosts of Lark and Feishu (default the hosts themselves)")
	fs.StringVar(&f.catalog, "model-catalog", "", "address of the public list of models, for the efforts they take (default https://models.dev/api.json; empty reads none)")
	fs.StringVar(&f.machines.Keeper, "keeper", "", "socket of the keeper of the containers (default none: there are no containers)")
	fs.StringVar(&f.machines.Docker, "docker", "", "socket of Docker, for the keeper (default /var/run/docker.sock)")
	fs.StringVar(&f.machines.Image, "machine-image", "", "image the keeper makes containers from (default ghcr.io/letterati/machine:latest)")
	fs.Int64Var(&f.machines.MemoryGB, "machine-memory-gb", 0, "memory one container may use, in GB (default 4)")
	fs.StringVar(&f.machines.Name, "machine-name", "", "what the names of the containers begin with (default letterati-machine)")
	return f
}

// Load reads the config file, if any, and applies the flags that were set.
func (f *Flags) Load() (Config, error) {
	cfg, err := f.read()
	if err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}

// LoadMachines is Load for the keeper: it has no use for anything else, and
// does not ask that the rest is there.
func (f *Flags) LoadMachines() (Machines, error) {
	cfg, err := f.read()
	if err == nil && cfg.Machines.Keeper == "" {
		err = errors.New("machines.keeper is required (or -keeper)")
	}
	return cfg.Machines, errors.Join(err, cfg.Machines.validate())
}

func (f *Flags) read() (Config, error) {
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
		case "public-url":
			cfg.Server.PublicURL = f.publicURL
		case "forward-url":
			cfg.Server.ForwardURL = f.forwardURL
		case "database-url":
			cfg.Database.URL = f.dbURL
		case "storage-url":
			cfg.Storage.URL = f.storageURL
		case "max-file-mb":
			cfg.Storage.MaxFileMB = f.maxFileMB
		case "key-file":
			cfg.Secrets.KeyFile = f.keyFile
		case "telegram-api":
			cfg.Telegram.API = f.telegram
		case "kibotos-api":
			cfg.Kibotos.API = f.kibotos
		case "lark-api":
			cfg.Lark.API = f.lark
		case "model-catalog":
			cfg.Models.Catalog = f.catalog
		case "keeper":
			cfg.Machines.Keeper = f.machines.Keeper
		case "docker":
			cfg.Machines.Docker = f.machines.Docker
		case "machine-image":
			cfg.Machines.Image = f.machines.Image
		case "machine-memory-gb":
			cfg.Machines.MemoryGB = f.machines.MemoryGB
		case "machine-name":
			cfg.Machines.Name = f.machines.Name
		}
	})
	return cfg, nil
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
	if c.Storage.URL == "" {
		errs = append(errs, errors.New("storage.url is required (or -storage-url)"))
	} else if _, err := files.Parse(c.Storage.URL); err != nil {
		errs = append(errs, fmt.Errorf("storage.url must be like http://key:secret@host:port/bucket: %w", err))
	}
	// A storage takes no more than 5 TB as one file, and few that much.
	if c.Storage.MaxFileMB < 1 || c.Storage.MaxFileMB > 100*1024 {
		errs = append(errs, errors.New("storage.max_file_mb must be from 1 to 102400"))
	}
	if _, _, err := net.SplitHostPort(c.Server.Listen); err != nil {
		errs = append(errs, fmt.Errorf("server.listen: %w", err))
	}
	errs = append(errs, c.Server.checkURLs())
	if !web(c.Telegram.API) {
		errs = append(errs, errors.New("telegram.api must be an http:// or https:// URL"))
	}
	if !web(c.Kibotos.API) {
		errs = append(errs, errors.New("kibotos.api must be an http:// or https:// URL"))
	}
	if c.Lark.API != "" && !web(c.Lark.API) {
		errs = append(errs, errors.New("lark.api must be an http:// or https:// URL"))
	}
	if c.Models.Catalog != "" && !web(c.Models.Catalog) {
		errs = append(errs, errors.New("models.catalog must be an http:// or https:// URL"))
	}
	return errors.Join(append(errs, c.Machines.validate())...)
}

// checkURLs sees to it that what an agent has made and Letterati's own pages are never
// of one origin.
func (s Server) checkURLs() error {
	var errs []error
	host := func(key, address string) string {
		u, err := url.Parse(address)
		if !web(address) || err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
			errs = append(errs, fmt.Errorf("server.%s must be like https://letterati.example.com, with nothing after the host", key))
			return ""
		}
		return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	}
	var public, forward string
	if s.PublicURL != "" {
		public = host("public_url", s.PublicURL)
	}
	if s.ForwardURL != "" {
		forward = host("forward_url", s.ForwardURL)
		if net.ParseIP(forward) != nil {
			errs = append(errs, errors.New("server.forward_url must name a domain, since an IP address has no subdomains"))
		}
		if s.PublicURL == "" {
			errs = append(errs, errors.New("server.public_url is required with server.forward_url (or -public-url)"))
		}
	}
	if public != "" && forward != "" && (public == forward || strings.HasSuffix(public, "."+forward)) {
		errs = append(errs, errors.New("server.public_url must neither be the domain of server.forward_url nor below it"))
	}
	return errors.Join(errs...)
}

// Docker takes such names for containers, volumes and networks alike.
var machineName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}$`)

func (m Machines) validate() error {
	var errs []error
	if m.Docker == "" {
		errs = append(errs, errors.New("machines.docker must be the path of Docker's socket"))
	}
	if m.Image == "" || strings.ContainsAny(m.Image, " \t\r\n?#") {
		errs = append(errs, errors.New("machines.image must be the name of an image"))
	}
	if m.MemoryGB < 1 || m.MemoryGB > 4096 {
		errs = append(errs, errors.New("machines.memory_gb must be from 1 to 4096"))
	}
	if !machineName.MatchString(m.Name) {
		errs = append(errs, errors.New("machines.name must be of letters, digits, dots, dashes and underscores"))
	}
	return errors.Join(errs...)
}

func web(address string) bool {
	u, err := url.Parse(address)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}
