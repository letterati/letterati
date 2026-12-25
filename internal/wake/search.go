package wake

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/timeline"
)

const (
	// searchTimeout is how long a search may take. Most are done in half a minute.
	searchTimeout = 2 * time.Minute
	// maxFound is how many characters of an answer an agent is shown, and
	// maxSources how many of its pages. Google's addresses have some hundred
	// characters; one longer than maxAddress is left out, as half of it would lead
	// nowhere.
	maxFound   = 6_000
	maxSources = 12
	maxTitle   = 200
	maxAddress = 1_000
	maxDetail  = 300
)

// searchWeb asks another model to look something up. That takes its time, so it is
// asked first, without a transaction, and the answer written down after it. When
// the core stops in between, closeCalls says that nothing came of it: it may have
// been answered, but nobody knows with what, and to ask once more is the agent's to
// decide.
func (w *wake) searchWeb(c llm.ToolCall) error {
	var args struct {
		Question string `json:"question"`
	}
	refused := ""
	if json.Unmarshal(c.Args, &args) != nil {
		refused = "bad_arguments"
	} else if args.Question = events.Clean(args.Question); args.Question == "" || utf8.RuneCountInString(args.Question) > prompt.MaxQuestion {
		refused = "web_search_empty"
	}
	if refused != "" {
		return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) { return w.voice.Say(refused), false, nil })
	}
	w.r.searches(w.agent.Member, true)
	found, err := w.find(args.Question)
	w.r.searches(w.agent.Member, false)
	if err != nil {
		return err
	}
	return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) {
		return w.voice.Found(found), found.Problem == "", nil
	})
}

// find asks the model that searches for the agent, and no other when that fails. Where
// none was chosen for that, it is the one the agent thinks with now, which may be a
// backup. An error means that the agent is stopped, or is the core's own.
func (w *wake) find(question string) (prompt.Found, error) {
	target, chosen, err := w.r.Searcher(w.ctx, w.agent.ID)
	if err != nil {
		return prompt.Found{}, err
	}
	if !chosen {
		target = w.model
	}
	if target.Provider == "" || !chosen && !target.Searches() {
		return prompt.Found{Problem: "none"}, nil
	}
	ctx, cancel := context.WithTimeout(w.ctx, searchTimeout)
	defer cancel()
	res, err := w.generate(ctx, target, w.voice.Question(question))
	if w.ctx.Err() != nil || errors.Is(err, errHalted) {
		return prompt.Found{}, errors.Join(err, w.ctx.Err())
	}
	found := prompt.Found{Model: target.Model}
	if err != nil {
		w.r.Log.Warn("a search failed", "model", target.String(), "err", err)
		found.Problem = string(llm.KindUnknown)
		if errors.Is(err, context.DeadlineExceeded) {
			found.Problem, found.Minutes = "late", int(searchTimeout/time.Minute)
		} else if e, ok := errors.AsType[*llm.Error](err); ok {
			found.Problem = string(e.Kind)
			if e.Err != nil {
				found.Detail, _ = cut(events.Clean(e.Err.Error()), maxDetail)
			}
		}
		return found, nil
	}
	if found.Text, found.Cut = cut(events.Clean(res.Text), maxFound); found.Text == "" {
		found.Problem = "empty"
		return found, nil
	}
	found.Cut = found.Cut || res.Truncated
	for _, s := range res.Sources {
		u, err := url.Parse(s.URL)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || len(u.String()) > maxAddress {
			continue
		}
		title, _ := cut(events.Clean(s.Title), maxTitle)
		found.Sources = append(found.Sources, llm.Source{Title: title, URL: u.String()})
		if len(found.Sources) == maxSources {
			break
		}
	}
	return found, nil
}

// cut returns the first characters of a text, and whether there are more.
func cut(s string, most int) (string, bool) {
	if utf8.RuneCountInString(s) <= most {
		return s, false
	}
	return strings.TrimSpace(string([]rune(s)[:most-1])) + "…", true
}
