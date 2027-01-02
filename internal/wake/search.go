package wake

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/calls"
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
		Model    string `json:"model"`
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
	found, err := w.find(args.Question, strings.TrimSpace(args.Model))
	w.r.searches(w.agent.Member, false)
	if err != nil {
		return err
	}
	return w.answer(c, func(pgx.Tx, *timeline.Writer) (string, bool, error) {
		return w.voice.Found(found), found.Problem == "", nil
	})
}

// searchers are what the agent calls the models that may search, where it can choose.
func searchers(list []llm.Target) []string {
	if len(list) < 2 {
		return nil
	}
	out := make([]string, len(list))
	for i, t := range list {
		out[i] = t.String()
	}
	return out
}

// find has one model search for the agent: the one it named, or else the first of the
// list. When that fails no other is asked: which one to ask then is the agent's to say.
// Where none was chosen for searching, it is the one the agent thinks with now, or where that
// cannot, the first of its others that can and is in no trouble. An error means that the agent
// is stopped, or is the core's own.
func (w *wake) find(question, name string) (prompt.Found, error) {
	list, chosen, err := w.r.Searchers(w.ctx, w.agent.ID)
	if err != nil {
		return prompt.Found{}, err
	}
	if !chosen {
		if list, err = w.r.Line(w.ctx, w.agent.ID, usage(w.agent)); err != nil {
			return prompt.Found{}, err
		}
		list = slices.DeleteFunc(slices.Insert(slices.Clone(list), 0, w.model), func(t llm.Target) bool {
			_, trouble := w.r.Outages.Of(t)
			return !t.Searches() || trouble && t != w.model
		})
		list = list[:min(len(list), 1)]
	}
	if len(list) == 0 {
		return prompt.Found{Problem: "none"}, nil
	}
	target, others := list[0], searchers(list)
	if name != "" {
		// What it was offered may be another list than that of now.
		i := slices.IndexFunc(list, func(t llm.Target) bool { return t.String() == name })
		if i < 0 {
			name, _ = cut(events.Clean(name), maxTitle)
			return prompt.Found{Problem: "unknown_model", Model: name, Others: others}, nil
		}
		target = list[i]
	}
	others = slices.DeleteFunc(others, func(o string) bool { return o == target.String() })
	ctx, cancel := context.WithTimeout(w.ctx, searchTimeout)
	defer cancel()
	res, err := calls.Do(ctx, calls.Store{Pool: w.r.Pool, Clock: w.r.Clock, Log: w.r.Log}, calls.Call{Agent: w.agent.ID, Purpose: calls.Search, Model: target},
		func() (llm.Result, calls.Outcome, error) {
			res, err := w.generate(ctx, target, w.voice.Question(question))
			return res, calls.Outcome{Usage: res.Usage, Empty: events.Clean(res.Text) == ""}, err
		})
	if w.ctx.Err() != nil || errors.Is(err, errHalted) || errors.Is(err, calls.ErrUnwritten) {
		return prompt.Found{}, errors.Join(err, w.ctx.Err())
	}
	found := prompt.Found{Model: target.Model, Others: others}
	if err != nil {
		w.r.Log.Warn("a search failed", "model", target.String(), "err", err)
		found.Problem = string(llm.KindUnknown)
		if errors.Is(err, context.DeadlineExceeded) {
			found.Problem, found.Minutes = "late", int(searchTimeout/time.Minute)
		} else if e, ok := errors.AsType[*llm.Error](err); ok {
			found.Problem = string(e.Kind)
			if e.Kind == llm.KindEffort { // the user can see it where they set it
				w.r.Outages.Failed(target, e)
			}
			if e.Err != nil {
				found.Detail, _ = cut(events.Clean(e.Err.Error()), maxDetail)
			}
		}
		return found, nil
	}
	w.r.Outages.Worked(target)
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
