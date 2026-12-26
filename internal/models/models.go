// Package models keeps which providers are connected and which model serves
// which use. The two are apart on purpose: a provider is only a way to reach
// models, and any use may take any of them. An agent may have a model of its
// own for a use, in place of the default.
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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/chatgpt"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/vault"
)

const (
	// Chat is the use of talking with the owner.
	Chat = "chat"
	// Search is that of searching the web for an agent. It need not have a model;
	// see SearchTarget.
	Search = "search"
	// Outside is that of private chats with people who are not the user. It need not
	// have a model either: then it is that of Chat.
	Outside = "outside"
)

// Usages are all the uses there are.
var Usages = []string{Chat, Search, Outside}

// ErrUnknown means that there is no such provider, use or agent.
var ErrUnknown = errors.New("no such provider, use or agent")

// ErrNoSearch means that a model cannot search the web.
var ErrNoSearch = errors.New("this model cannot search the web")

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

// Service keeps the providers and uses.
type Service struct {
	// Outages are which models are in trouble. Whoever asks one notes it there.
	Outages *Outages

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

// Connect checks an API key and keeps it. When there is no model to talk with yet,
// that is one of this provider's. A key or an address that does not work is a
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
		if err := q.PutProvider(ctx, row); err != nil || len(list) == 0 || llm.IsCompatible(row.ID) {
			return err
		}
		return q.PutUsageIfNone(ctx, dbq.PutUsageIfNoneParams{Usage: Chat, Provider: row.ID, Model: list[0].ID})
	})
	if err != nil {
		return fmt.Errorf("keep the provider: %w", err)
	}
	s.Outages.forget(row.ID)
	s.log.Info("connected a provider", "provider", row.ID, "models", len(list))
	return nil
}

// Disconnect forgets a provider's credential. The uses that relied on it have
// no model until another is chosen, the agents that had one of its models for their
// own have the default again, and none of its models is a backup any more.
func (s *Service) Disconnect(ctx context.Context, provider string) error {
	if err := dbq.New(s.pool).DeleteProvider(ctx, provider); err != nil {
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
	return llm.Models(ctx, provider, access)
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

// Target is the model that serves an agent for a use: its own, or else the
// default. Its Provider is empty when there is neither.
func (s *Service) Target(ctx context.Context, agent uuid.UUID, usage string) (llm.Target, error) {
	r, err := dbq.New(s.pool).GetTarget(ctx, dbq.GetTargetParams{AgentID: agent, Usage: usage})
	if errors.Is(err, pgx.ErrNoRows) {
		return llm.Target{}, nil
	}
	if err != nil {
		return llm.Target{}, fmt.Errorf("read the model of agent %s: %w", agent, err)
	}
	return llm.Target{Provider: r.Provider, Model: r.Model, Context: Length{Listed: int(r.Listed), Said: int(r.Said)}.context()}, nil
}

// talks is the model an agent talks with for a use, which is that of Chat where none is
// chosen for Outside.
func (s *Service) talks(ctx context.Context, agent uuid.UUID, usage string) (llm.Target, error) {
	t, err := s.Target(ctx, agent, usage)
	if err != nil || t.Provider != "" || usage == Chat {
		return t, err
	}
	return s.Target(ctx, agent, Chat)
}

// SearchTarget is the model that searches the web for an agent: the one chosen for
// that, or else the one the agent talks with, if that can. Its Provider is empty
// when there is neither. chosen tells the first from the second.
func (s *Service) SearchTarget(ctx context.Context, agent uuid.UUID) (t llm.Target, chosen bool, err error) {
	t, err = s.Target(ctx, agent, Search)
	if err != nil || t.Provider != "" {
		return t, true, err
	}
	if t, err = s.Target(ctx, agent, Chat); err != nil || !t.Searches() {
		return llm.Target{}, false, err
	}
	return t, false, nil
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

// SetOwn gives an agent a model of its own for a use, or with nil the default
// again. The model's provider has to be connected, and a compatible one's is
// tried first.
func (s *Service) SetOwn(ctx context.Context, agent uuid.UUID, usage string, t *llm.Target) error {
	if t != nil {
		if err := s.Try(ctx, *t); err != nil {
			return err
		}
	}
	return SetOwn(ctx, s.pool, agent, usage, t)
}

// SetOwn is the Service's, within a transaction, and so without a try. Whoever
// calls it has seen to that before (Tried).
func SetOwn(ctx context.Context, db dbq.DBTX, agent uuid.UUID, usage string, t *llm.Target) error {
	q := dbq.New(db)
	if t == nil {
		if err := q.DeleteOwnUsage(ctx, dbq.DeleteOwnUsageParams{AgentID: agent, Usage: usage}); err != nil {
			return fmt.Errorf("go back to the default model: %w", err)
		}
		return nil
	}
	if !slices.Contains(Usages, usage) || t.Model == "" {
		return ErrUnknown
	}
	return chosen(t.Provider, q.PutOwnUsage(ctx, dbq.PutOwnUsageParams{AgentID: agent, Usage: usage, Provider: t.Provider, Model: t.Model}))
}

// chosen says what became of choosing a provider's model.
func chosen(provider string, err error) error {
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.Code == "23503" { // foreign_key_violation
		if e.ConstraintName == "agent_usages_agent_id_fkey" {
			return ErrUnknown
		}
		return &llm.Error{Kind: llm.KindNotConnected, Provider: provider}
	}
	if err != nil {
		return fmt.Errorf("choose the model: %w", err)
	}
	return nil
}

// Targets lists the default model of every use that has one.
func (s *Service) Targets(ctx context.Context) (map[string]llm.Target, error) {
	rows, err := dbq.New(s.pool).ListUsages(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the uses: %w", err)
	}
	out := make(map[string]llm.Target, len(rows))
	for _, r := range rows {
		out[r.Usage] = llm.Target{Provider: r.Provider, Model: r.Model}
	}
	return out, nil
}

// SetTarget chooses the default model of a use. Its provider has to be
// connected, and a compatible one's model is tried first. For Search and Outside
// there may be none, which an empty target says.
func (s *Service) SetTarget(ctx context.Context, usage string, t llm.Target) error {
	if (usage == Search || usage == Outside) && t == (llm.Target{}) {
		if err := dbq.New(s.pool).DeleteUsage(ctx, usage); err != nil {
			return fmt.Errorf("choose no model: %w", err)
		}
		return nil
	}
	if usage == Search && !t.Searches() {
		return ErrNoSearch
	}
	if !slices.Contains(Usages, usage) || t.Model == "" {
		return ErrUnknown
	}
	if err := s.Try(ctx, t); err != nil {
		return err
	}
	return chosen(t.Provider, dbq.New(s.pool).PutUsage(ctx, dbq.PutUsageParams{Usage: usage, Provider: t.Provider, Model: t.Model}))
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
