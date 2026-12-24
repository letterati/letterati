package models

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
)

// Compatible is a server that speaks as OpenAI does: a service, or a program on
// the user's own computer.
type Compatible struct {
	// ID is that of one to change; empty for another one.
	ID      string
	Name    string
	BaseURL string
	// Key is empty for a server that asks for none, and nil to keep the one
	// there is.
	Key *string
	// Context is how many tokens its models take; 0 when the user does not say.
	Context int
}

// ConnectCompatible connects one, or changes it, and returns its id. When it
// cannot be reached, or refuses the key, nothing changes. It may have no list of
// its models.
func (s *Service) ConnectCompatible(ctx context.Context, c Compatible) (string, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || utf8.RuneCountInString(c.Name) > maxName || !utf8.ValidString(c.Name) || strings.ContainsFunc(c.Name, unicode.IsControl) ||
		c.Context != 0 && c.Context < SmallestContext || c.Context > maxContext {
		return "", ErrCompatible
	}
	url, err := cleanBaseURL(c.BaseURL)
	if err != nil {
		return "", err
	}
	if url == "" {
		return "", ErrBaseURL
	}
	access := llm.Access{BaseURL: url, Name: c.Name}
	if c.ID == "" {
		c.ID = llm.NewCompatible()
	} else {
		if !llm.IsCompatible(c.ID) {
			return "", ErrUnknown
		}
		row, err := dbq.New(s.pool).GetProvider(ctx, c.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", &llm.Error{Kind: llm.KindNotConnected, Provider: c.ID, Name: c.Name}
		}
		if err != nil {
			return "", fmt.Errorf("read the provider: %w", err)
		}
		key, _ := s.vault.Open(sealName(c.ID), row.Credential) // one that is lost is entered again
		access.Key = string(key)
	}
	if c.Key != nil {
		access.Key = strings.TrimSpace(*c.Key)
	}
	row := dbq.PutProviderParams{ID: c.ID, BaseURL: url, Name: c.Name, ContextLength: int32(c.Context)} //nolint:gosec // at most maxContext
	if err := s.connect(ctx, row, access, []byte(access.Key)); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for t := range s.tried {
		if t.Provider == c.ID {
			delete(s.tried, t) // there may be another server at another address
		}
	}
	return c.ID, nil
}

// maxContext is more than any model takes.
const maxContext = 100_000_000

// Try finds out whether a model of a compatible provider is there and calls tools,
// without which an agent could not even speak. Nobody else could say so before it
// is chosen. It may take minutes, while a local model is loaded.
func (s *Service) Try(ctx context.Context, t llm.Target) error {
	if !llm.IsCompatible(t.Provider) {
		return nil
	}
	access, err := s.Access(ctx, t.Provider)
	if err != nil {
		return err
	}
	if err := s.client.Try(ctx, t, prompt.Trial()); err != nil {
		if e, ok := errors.AsType[*llm.Error](err); ok {
			e.Name = access.Name
		}
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tried[t] = true
	return nil
}

// Tried is Try, but for a model that did well before. Where a model goes along
// with something else, that need not wait for it twice.
func (s *Service) Tried(ctx context.Context, t llm.Target) error {
	s.mu.Lock()
	well := s.tried[t]
	s.mu.Unlock()
	if well {
		return nil
	}
	return s.Try(ctx, t)
}
