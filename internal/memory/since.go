package memory

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/db/dbq"
)

// Changed is how the private or the public memory has become another one.
type Changed struct {
	// Which is ThePrivate or ThePublic.
	Which string
	// Gone are the lines that are no longer in it, and Come those that are new.
	Gone, Come []string
	// Whole is all of it as it is now, where that says no more than the lines would.
	Whole string
	// Blank says that there is nothing in it any more.
	Blank bool
}

// Any reports whether an agent has to be told of it. Lines in another order say the same.
func (c Changed) Any() bool { return c.Blank || len(c.Gone)+len(c.Come) > 0 }

// Since is how one of the two, ThePrivate or ThePublic, has changed since an agent saw it,
// and which version it is now. That it saw is the version seen, or, when that is 0, the text was.
func Since(ctx context.Context, q dbq.DBTX, agent uuid.UUID, which string, seen int, was string) (Changed, int, error) {
	var now string
	var version int
	db := dbq.New(q)
	if which == ThePublic {
		m, err := latestPublic(ctx, q, agent)
		if err != nil {
			return Changed{}, 0, err
		}
		now, version = m.Text, int(m.Version)
	} else {
		m, err := latest(ctx, q, agent, "")
		if err != nil {
			return Changed{}, 0, err
		}
		now, version = m.Text, int(m.Version)
	}
	if seen == version {
		return Changed{}, version, nil
	}
	if seen != 0 {
		var err error
		if which == ThePublic {
			was, err = db.PublicMemoryAt(ctx, dbq.PublicMemoryAtParams{AgentID: agent, Version: int32(seen)}) //nolint:gosec // it was one
		} else {
			was, err = db.MemoryAt(ctx, dbq.MemoryAtParams{AgentID: agent, Name: "", Version: int32(seen)}) //nolint:gosec // it was one
		}
		if err != nil {
			return Changed{}, 0, fmt.Errorf("read version %d of the %s memory: %w", seen, which, err)
		}
	}
	return changed(which, was, now), version, nil
}

func changed(which, was, now string) Changed {
	c := Changed{Which: which, Gone: without(was, now), Come: without(now, was)}
	if !c.Any() {
		return c
	}
	size := 0
	for _, l := range append(c.Gone[:len(c.Gone):len(c.Gone)], c.Come...) {
		size += utf8.RuneCountInString(l)
	}
	switch {
	case strings.TrimSpace(now) == "":
		return Changed{Which: which, Blank: true}
	case size >= utf8.RuneCountInString(now):
		return Changed{Which: which, Come: c.Come, Gone: c.Gone, Whole: now}
	}
	return c
}

// without are the lines of a text that another does not have, each as often as it has more
// of them.
func without(text, other string) []string {
	has := map[string]int{}
	for l := range strings.Lines(other) {
		has[strings.TrimSpace(l)]++
	}
	var out []string
	for l := range strings.Lines(text) {
		l = strings.TrimRight(l, " \t\r\n")
		key := strings.TrimSpace(l)
		if key == "" {
			continue
		}
		if has[key]--; has[key] < 0 {
			out = append(out, l)
		}
	}
	return out
}
