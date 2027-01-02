// Package models keeps which providers are connected and which models serve
// which use, a list in order for each. The two are apart on purpose: a provider is
// only a way to reach models, and any use may take any of them. An agent may have a
// list of its own for a use, in place of the default.
package models

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/chatgpt"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/vault"
)

// ErrUnknown means that there is no such provider, use or agent.
var ErrUnknown = errors.New("no such provider, use or agent")

// ErrBaseURL means that a base URL cannot be one.
var ErrBaseURL = errors.New("a base URL is a full http or https address, without a query")

// ErrCompatible means that a compatible provider lacks a name.
var ErrCompatible = fmt.Errorf("a compatible provider has a name of at most %d characters", maxName)

const maxName = 60

// Provider is one that is connected.
type Provider struct {
	ID      string
	Account string
	BaseURL string
	// Name is what the user calls a compatible one.
	Name string
	// Lost says that a compatible one's key no longer opens. Everything else
	// about it is known, so it is still there to be connected again.
	Lost bool
}

// Named are the providers by their ids and by what the user calls them, and nothing else of
// them. Unlike Service.Providers it can be asked within a transaction, which would otherwise
// wait for a second connection while it holds one.
func Named(ctx context.Context, db dbq.DBTX) ([]Provider, error) {
	rows, err := dbq.New(db).ListProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the providers: %w", err)
	}
	out := make([]Provider, len(rows))
	for i, r := range rows {
		out[i] = Provider{ID: r.ID, Name: r.Name}
	}
	return out, nil
}

// Service keeps the providers and the lists.
type Service struct {
	// Outages are which models are in trouble. Whoever asks one notes it there.
	Outages *Outages
	// Known says which efforts a model takes by its name alone, whoever serves it, and whether
	// it knows. It counts where the provider's own list does not say. It may be nil.
	Known func(model string) (levels []string, known bool)

	pool    *pgxpool.Pool
	vault   *vault.Vault
	chatgpt *chatgpt.Client
	client  *llm.Client
	clock   clock.Clock
	log     *slog.Logger

	// chatgptBaseURL is empty but in tests.
	chatgptBaseURL string

	mu          sync.Mutex
	pausedUntil time.Time // see chatGPTAccess
	// sees are the models of OpenRouter's that take pictures, as its list said
	// at listed.
	listing sync.Mutex
	sees    map[string]bool
	listed  time.Time
	// tried are the models of compatible providers that called a tool.
	tried map[llm.Target]bool
	// efforts are what the providers' models take, as their lists said.
	offering sync.Mutex
	efforts  map[string]offered
}

// New returns the service.
func New(pool *pgxpool.Pool, v *vault.Vault, c clock.Clock, log *slog.Logger) *Service {
	s := &Service{Outages: NewOutages(c), pool: pool, vault: v, chatgpt: chatgpt.New(c), clock: c, log: log, tried: map[llm.Target]bool{}}
	s.client = llm.NewClient(s.Access, log)
	return s
}

// Providers lists the connected ones in llm's order, and then the compatible ones,
// the oldest first. One whose credential no longer opens counts as not connected:
// it has to be entered again.
func (s *Service) Providers(ctx context.Context) ([]Provider, error) {
	rows, err := dbq.New(s.pool).ListProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the providers: %w", err)
	}
	place := func(r dbq.Provider) int {
		if i := slices.Index(llm.Providers, r.ID); i >= 0 {
			return i
		}
		return len(llm.Providers)
	}
	slices.SortStableFunc(rows, func(a, b dbq.Provider) int { return cmp.Compare(place(a), place(b)) })
	var out []Provider
	for _, r := range rows {
		_, lost := s.vault.Open(sealName(r.ID), r.Credential)
		if lost != nil {
			s.log.Warn("a provider's credential does not open; it has to be connected again", "provider", r.ID)
			if !llm.IsCompatible(r.ID) {
				continue
			}
		}
		out = append(out, Provider{ID: r.ID, Account: r.Account, BaseURL: r.BaseURL, Name: r.Name, Lost: lost != nil})
	}
	return out, nil
}

// Connect checks an API key and keeps it. When there is no model to talk with, since
// none is chosen or none of those is connected, that is one of this provider's. A key or an address that does not work is a
// *llm.Error, and nothing changes.
func (s *Service) Connect(ctx context.Context, provider, key, baseURL string) error {
	if !slices.Contains(llm.Providers, provider) || provider == llm.ProviderChatGPT {
		return ErrUnknown
	}
	baseURL, err := cleanBaseURL(baseURL)
	if err != nil {
		return err
	}
	access := llm.Access{Key: strings.TrimSpace(key), BaseURL: baseURL}
	return s.connect(ctx, dbq.PutProviderParams{ID: provider, BaseURL: baseURL}, access, []byte(access.Key))
}

func (s *Service) connect(ctx context.Context, row dbq.PutProviderParams, access llm.Access, credential []byte) error {
	list, err := llm.Models(ctx, row.ID, access)
	if err != nil {
		return err
	}
	row.Credential, row.ConnectedAt = s.vault.Seal(sealName(row.ID), credential), s.clock.Now()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// A compatible one's list says nothing about what its models are good
		// for: the user chooses, and that is tried.
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		if err := q.PutProvider(ctx, row); err != nil || len(list) == 0 || llm.IsCompatible(row.ID) {
			return err
		}
		first := slices.IndexFunc(list, func(m llm.Model) bool { return m.Context == 0 || m.Context >= llm.SmallestContext })
		if first < 0 {
			return nil // the user has to say that one of these will do
		}
		return q.AddModelIfNone(ctx, dbq.AddModelIfNoneParams{Usage: Chat, Provider: row.ID, Model: list[first].ID})
	})
	if err != nil {
		return fmt.Errorf("keep the provider: %w", err)
	}
	s.Outages.forget(row.ID)
	s.log.Info("connected a provider", "provider", row.ID, "models", len(list))
	return nil
}

// Disconnect forgets a provider's credential. Its models keep their places in the lists,
// and are passed over until it is connected again. A compatible one never is, since the
// next is another one, so its models leave every list: an agent that is left without any
// to talk with in a list of its own has the default one again.
func (s *Service) Disconnect(ctx context.Context, provider string) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		if llm.IsCompatible(provider) {
			if err := q.DeleteModelsOfProvider(ctx, provider); err != nil {
				return err
			}
		}
		return q.DeleteProvider(ctx, provider)
	})
	if err != nil {
		return fmt.Errorf("disconnect the provider: %w", err)
	}
	s.Outages.forget(provider)
	s.log.Info("disconnected a provider", "provider", provider)
	return nil
}

// Models lists what a connected provider offers.
func (s *Service) Models(ctx context.Context, provider string) ([]llm.Model, error) {
	access, err := s.Access(ctx, provider)
	if err != nil {
		return nil, err
	}
	list, err := llm.Models(ctx, provider, access)
	for i, m := range list {
		if m.Unsaid {
			list[i].Efforts = s.UsualEfforts(llm.Target{Provider: provider, Model: m.ID})
		}
	}
	return list, err
}

// Access is what llm.Client needs to call a provider.
func (s *Service) Access(ctx context.Context, provider string) (llm.Access, error) {
	row, err := dbq.New(s.pool).GetProvider(ctx, provider)
	if errors.Is(err, pgx.ErrNoRows) {
		return llm.Access{}, &llm.Error{Kind: llm.KindNotConnected, Provider: provider}
	}
	if err != nil {
		return llm.Access{}, fmt.Errorf("read the provider: %w", err)
	}
	key, err := s.vault.Open(sealName(provider), row.Credential)
	if err != nil {
		return llm.Access{}, &llm.Error{Kind: llm.KindNotConnected, Provider: provider, Err: err}
	}
	if provider == llm.ProviderChatGPT {
		return s.chatGPTAccess(ctx, key)
	}
	return llm.Access{Key: string(key), BaseURL: row.BaseURL, Name: row.Name}, nil
}

// keepList is how long the word of OpenRouter's list counts.
const keepList = 24 * time.Hour

// Sees reports whether a model takes pictures, as far as anybody knows. All that
// the vendors themselves offer to talk with do, and one that does not refuses the
// request. A compatible provider has no way to say, so it is found out the same
// way (internal/wake). OpenRouter has many that do not, and says so.
func (s *Service) Sees(ctx context.Context, t llm.Target) bool {
	if t.Provider != llm.ProviderOpenRouter {
		return true
	}
	s.listing.Lock()
	defer s.listing.Unlock()
	if _, known := s.sees[t.Model]; !known || s.clock.Now().Sub(s.listed) > keepList {
		list, err := s.Models(ctx, t.Provider)
		if err != nil {
			s.log.Warn("no list of the models that take pictures", "provider", t.Provider, "err", err)
			return s.sees[t.Model]
		}
		s.sees, s.listed = map[string]bool{t.Model: false}, s.clock.Now()
		for _, m := range list {
			s.sees[m.ID] = !m.Blind
		}
	}
	return s.sees[t.Model]
}

func sealName(provider string) string { return "provider:" + provider }

func cleanBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrBaseURL
	}
	return strings.TrimRight(u.String(), "/"), nil
}
