// Package live holds ephemeral text that is still being written and has not
// reached the database yet: a coding agent's thinking, intermediate words,
// reply or running command output, and later an agent's reply. Everything here
// lives in memory and is bounded; a restarted core starts empty and the
// finished record still arrives through the database.
package live

import (
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/space"
)

// Kind is what kind of live text is streaming.
type Kind string

const (
	// Thought is reasoning in progress.
	Thought Kind = "thought"
	// Words is intermediate commentary written on the way.
	Words Kind = "words"
	// Reply is a message being written to the conversation.
	Reply Kind = "reply"
	// Output is stdout/stderr of a running command.
	Output Kind = "output"
)

const (
	// maxText bounds one streaming thought, commentary or reply in memory.
	maxText = 128 << 10
	// maxOutput bounds the live tail kept for a running command.
	maxOutput = 64 << 10
	// maxParts bounds how many indexed sections one item may hold.
	maxParts = 64
)

// ID identifies one live item within the hub.
type ID struct {
	Conversation uuid.UUID
	Turn         uuid.UUID
	Key          string
}

// Item is one live stream as a watcher sees it.
type Item struct {
	ID
	Author    uuid.UUID
	Parent    string
	Kind      Kind
	Text      string
	StartedAt time.Time
}

// Update changes one live item, or clears matching items.
type Update struct {
	Conversation uuid.UUID
	Author       uuid.UUID
	Turn         uuid.UUID
	Parent       string
	Key          string
	Kind         Kind
	// Part indexes sub-sections that stream separately, joined with blank lines.
	Part int
	// Text is appended to Part unless Replace is true.
	Text    string
	Replace bool
	// Clear removes matching item(s). When Key is set, removes that exact item;
	// otherwise removes all matching items: AllParents matches every parent (used
	// for whole-turn or whole-author clears), while without AllParents Parent must
	// match exactly (empty Parent matches top-level items alone). Empty Kind
	// matches all kinds.
	Clear      bool
	AllParents bool
}

type entry struct {
	Item
	order uint64
	parts []string
}

// Hub keeps the live items of all running conversations and rings when any
// changes.
type Hub struct {
	clock clock.Clock

	mu    sync.Mutex
	items map[ID]*entry
	seq   uint64
	rev   uint64
	bell  bell.Bell
}

// New returns an empty Hub using c for item start timestamps.
func New(c clock.Clock) *Hub {
	return &Hub{clock: c, items: map[ID]*entry{}}
}

// Next returns a channel that closes with the next change to the hub.
func (h *Hub) Next() <-chan struct{} { return h.bell.Next() }

// Rev returns a revision that grows with every mutation.
func (h *Hub) Rev() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.rev
}

// Snapshot returns all active live items in creation order and the current revision.
func (h *Hub) Snapshot() ([]Item, uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.items) == 0 {
		return nil, h.rev
	}
	list := make([]*entry, 0, len(h.items))
	for _, e := range h.items {
		list = append(list, e)
	}
	slices.SortFunc(list, func(a, b *entry) int {
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return 0
	})
	out := make([]Item, len(list))
	for i, e := range list {
		out[i] = e.Item
	}
	return out, h.rev
}

// Apply mutates or clears live items and rings on any change.
func (h *Hub) Apply(u Update) {
	if h == nil {
		return
	}
	h.mu.Lock()
	changed := h.applyLocked(u)
	if changed {
		h.rev++
	}
	h.mu.Unlock()
	if changed {
		h.bell.Ring()
	}
}

func (h *Hub) applyLocked(u Update) bool {
	if u.Clear {
		return h.clearLocked(u)
	}
	if u.Conversation == uuid.Nil || u.Key == "" || u.Kind == "" || u.Text == "" {
		return false
	}
	part := max(0, min(u.Part, maxParts-1))
	id := ID{Conversation: u.Conversation, Turn: u.Turn, Key: u.Key}
	e, ok := h.items[id]
	if !ok {
		h.seq++
		e = &entry{
			Item: Item{
				ID:        id,
				Author:    u.Author,
				Parent:    u.Parent,
				Kind:      u.Kind,
				StartedAt: h.clock.Now(),
			},
			order: h.seq,
		}
		h.items[id] = e
	}
	e.Author = u.Author
	if u.Parent != "" {
		e.Parent = u.Parent
	}
	e.Kind = u.Kind
	if len(e.parts) <= part {
		e.parts = append(e.parts, make([]string, part-len(e.parts)+1)...)
	}
	chunk := space.Clean(u.Text)
	if u.Replace {
		e.parts[part] = chunk
	} else {
		e.parts[part] += chunk
	}
	if e.Kind == Output {
		e.parts[part] = keepTail(e.parts[part], maxOutput)
	} else {
		e.parts[part] = keepEnds(e.parts[part], maxText)
	}
	next := joinParts(e.parts)
	if e.Kind == Output {
		next = keepTail(next, maxOutput)
	} else {
		next = keepEnds(next, maxText)
	}
	if ok && next == e.Text {
		return false
	}
	e.Text = next
	return true
}

func (h *Hub) clearLocked(u Update) bool {
	if u.Key != "" {
		id := ID{Conversation: u.Conversation, Turn: u.Turn, Key: u.Key}
		if _, ok := h.items[id]; !ok {
			return false
		}
		delete(h.items, id)
		return true
	}
	changed := false
	for id, e := range h.items {
		if u.Conversation != uuid.Nil && id.Conversation != u.Conversation {
			continue
		}
		if u.Turn != uuid.Nil && id.Turn != u.Turn {
			continue
		}
		if u.Author != uuid.Nil && e.Author != u.Author {
			continue
		}
		if !u.AllParents && e.Parent != u.Parent {
			continue
		}
		if u.Kind != "" && e.Kind != u.Kind {
			continue
		}
		delete(h.items, id)
		changed = true
	}
	return changed
}

// ClearTurn removes every live item belonging to turn.
func (h *Hub) ClearTurn(turn uuid.UUID) {
	if h == nil || turn == uuid.Nil {
		return
	}
	h.Apply(Update{Turn: turn, Clear: true, AllParents: true})
}

// ClearAuthor removes every live item belonging to author.
func (h *Hub) ClearAuthor(author uuid.UUID) {
	if h == nil || author == uuid.Nil {
		return
	}
	h.Apply(Update{Author: author, Clear: true, AllParents: true})
}

func joinParts(parts []string) string {
	var nonEmpty []string
	for _, p := range parts {
		if p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	return strings.Join(nonEmpty, "\n\n")
}

// keepTail keeps at most most bytes from the end of s on a UTF-8 boundary.
func keepTail(s string, most int) string {
	if len(s) <= most {
		return s
	}
	tail := s[len(s)-most:]
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return tail
}

// keepEnds keeps at most most bytes of s (beginning and end) on UTF-8 boundaries.
func keepEnds(s string, most int) string {
	if len(s) <= most {
		return s
	}
	head, tail := s[:most/2], s[len(s)-most/2:]
	for len(head) > 0 && !utf8.RuneStart(s[len(head)]) {
		head = head[:len(head)-1]
	}
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return head + "\n…\n" + tail
}
