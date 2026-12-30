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

// Compatible is a server that speaks as OpenAI or Anthropic does: a service, or a
// program on the user's own computer.
type Compatible struct {
	// ID is that of one to change; empty for another one.
	ID string
	// API is which of the two another one speaks (llm.APIOpenAI). One that is there keeps
	// its own: what was thought and said with it is written down as that API has it.
	API     string
	Name    string
	BaseURL string
	// Key is empty for a server that asks for none, and nil to keep the one
	// there is.
	Key *string
}

// ConnectCompatible connects one, or changes it, and returns its id. When it
// cannot be reached, or refuses the key, nothing changes. It may have no list of
// its models.
func (s *Service) ConnectCompatible(ctx context.Context, c Compatible) (string, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || utf8.RuneCountInString(c.Name) > maxName || !utf8.ValidString(c.Name) || strings.ContainsFunc(c.Name, unicode.IsControl) {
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
		if c.API != llm.APIOpenAI && c.API != llm.APIAnthropic {
			return "", ErrUnknown
		}
		c.ID = llm.NewCompatible(c.API)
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
	row := dbq.PutProviderParams{ID: c.ID, BaseURL: url, Name: c.Name}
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

// Try finds out whether a model of a compatible provider is there and calls tools,
// without which an agent could not even speak. Nobody else could say so before it
// is chosen. It may take minutes, while a local model is loaded.
//
// It also writes down how much the model takes by the provider's list, and refuses
// one that takes too little by that, unless the user has said that it takes more.
// Whoever chooses a model tries it first, so this is there with every choice, and
// what kept the model from being asked until now is forgotten with it.
//
// It does not try an effort. Whether that is taken is found out as with any provider,
// when the model is asked (llm.KindEffort).
func (s *Service) Try(ctx context.Context, t llm.Target) error {
	t.Effort = ""
	if llm.OnlySpeaks(t.Provider) {
		return ErrUnknown
	}
	if !llm.IsCompatible(t.Provider) {
		s.Outages.Worked(t)
		return nil
	}
	access, err := s.Access(ctx, t.Provider)
	if err != nil {
		return err
	}
	listed, known := s.listedLength(ctx, t, access)
	if tooSmall(listed) {
		if l, err := s.length(ctx, t.Provider, t.Model); err != nil {
			return err
		} else if l.CustomContextLength == 0 {
			return &llm.Error{Kind: llm.KindTooSmall, Provider: t.Provider, Name: access.Name}
		}
	}
	if err := s.client.Try(ctx, t, prompt.Trial()); err != nil {
		if e, ok := errors.AsType[*llm.Error](err); ok {
			e.Name = access.Name
		}
		return err
	}
	if known {
		err := dbq.New(s.pool).PutListedContextLength(ctx, dbq.PutListedContextLengthParams{Provider: t.Provider, Model: t.Model, ListedContextLength: listed})
		if err := chosen(t.Provider, err); err != nil {
			return err
		}
	}
	s.Outages.Worked(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tried[t] = true
	return nil
}

// Tried is Try, but for a model that did well before. Where a model goes along
// with something else, that need not wait for it twice.
func (s *Service) Tried(ctx context.Context, t llm.Target) error {
	t.Effort = ""
	s.mu.Lock()
	well := s.tried[t]
	s.mu.Unlock()
	if well {
		s.Outages.Worked(t)
		return nil
	}
	return s.Try(ctx, t)
}
