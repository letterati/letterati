package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/chatgpt"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/llm"
)

// refreshPause is how long a token that still works is used after a refresh
// failed, before the next try.
const refreshPause = time.Minute

// errGone means that the owner disconnected meanwhile.
var errGone = errors.New("disconnected")

// chatGPTCredential is what is sealed for ChatGPT, in place of an API key.
type chatGPTCredential struct {
	ClientID string         `json:"client_id"`
	Tokens   chatgpt.Tokens `json:"tokens"`
}

// StartChatGPT returns the page on which the owner approves the login. port
// is the core's own.
func (s *Service) StartChatGPT(ctx context.Context, port int) (string, error) {
	q := dbq.New(s.pool)
	clientID, err := q.GetChatGPTClient(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("read the ChatGPT client: %w", err)
	}
	inst, err := q.EnsureInstallation(ctx, s.clock.Now())
	if err != nil {
		return "", fmt.Errorf("read the installation: %w", err)
	}
	return s.chatgpt.Start(clientID, inst.InstallID.String(), port), nil
}

// FinishChatGPT takes the address the login ended at and connects ChatGPT.
func (s *Service) FinishChatGPT(ctx context.Context, callback string) error {
	grant, err := s.chatgpt.Finish(ctx, callback)
	if grant.ClientID != "" {
		// Kept even if the rest failed: the registration has happened.
		if err := dbq.New(s.pool).PutChatGPTClient(ctx, grant.ClientID); err != nil {
			return fmt.Errorf("keep the ChatGPT client: %w", err)
		}
	}
	if err != nil {
		return err
	}
	credential, err := json.Marshal(chatGPTCredential{ClientID: grant.ClientID, Tokens: grant.Tokens})
	if err != nil {
		return err
	}
	return s.connect(ctx, dbq.PutProviderParams{ID: llm.ProviderChatGPT, Account: grant.Email},
		llm.Access{Key: grant.Tokens.Access, BaseURL: s.chatgptBaseURL}, credential)
}

// chatGPTAccess returns an access token that works, renewing it when it is
// time to. The refresh token changes with every use, so this holds the row,
// and goes on when the caller gives up: a new token must not get lost.
func (s *Service) chatGPTAccess(ctx context.Context, credential []byte) (llm.Access, error) {
	var have chatGPTCredential
	if err := json.Unmarshal(credential, &have); err != nil {
		return llm.Access{}, &llm.Error{Kind: llm.KindNotConnected, Provider: llm.ProviderChatGPT, Err: err}
	}
	now := s.clock.Now()
	if now.Before(have.Tokens.RefreshAt) || (now.Before(s.pauseEnd()) && now.Before(have.Tokens.ExpiresAt)) {
		return llm.Access{Key: have.Tokens.Access, BaseURL: s.chatgptBaseURL}, nil
	}
	ctx = context.WithoutCancel(ctx)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		row, err := q.LockProvider(ctx, llm.ProviderChatGPT)
		if errors.Is(err, pgx.ErrNoRows) {
			return errGone
		}
		if err != nil {
			return err
		}
		raw, err := s.vault.Open(sealName(row.ID), row.Credential)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &have); err != nil {
			return err
		}
		if now.Before(have.Tokens.RefreshAt) {
			return nil // another call renewed it meanwhile
		}
		if have.Tokens, err = s.chatgpt.Refresh(ctx, have.ClientID, have.Tokens); err != nil {
			return err
		}
		if raw, err = json.Marshal(have); err != nil {
			return err
		}
		return q.SetCredential(ctx, dbq.SetCredentialParams{ID: row.ID, Credential: s.vault.Seal(sealName(row.ID), raw)})
	})
	if errors.Is(err, errGone) {
		return llm.Access{}, &llm.Error{Kind: llm.KindNotConnected, Provider: llm.ProviderChatGPT}
	}
	if err != nil {
		var old chatGPTCredential
		if json.Unmarshal(credential, &old) == nil && now.Before(old.Tokens.ExpiresAt) {
			s.log.Warn("could not renew ChatGPT's token; using the one there is", "err", err)
			s.pause(now.Add(refreshPause))
			return llm.Access{Key: old.Tokens.Access, BaseURL: s.chatgptBaseURL}, nil
		}
		return llm.Access{}, err
	}
	return llm.Access{Key: have.Tokens.Access, BaseURL: s.chatgptBaseURL}, nil
}

func (s *Service) pauseEnd() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pausedUntil
}

func (s *Service) pause(until time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pausedUntil = until
}
