package im

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/db/dbq"
)

// Door is a room that a message leads to, or the page of a secret, for a platform that can show that as a button.
type Door struct{ Label, URL string }

const (
	// address is that of a room's page, whatever the domain: Letterati may have moved since
	// an agent was given it. Another Letterati has such addresses, too, so it is only one of
	// the user's once there is a room of that id. The Web UI goes by the same
	// (web/src/lib/room-link.ts).
	site    = `https?://[^\s/?#()\[\]<>]+`
	address = `/rooms/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})`
)

var (
	// link is one in Markdown, with its words, or an address by itself.
	link = regexp.MustCompile(`\[((?:[^\[\]\n\\]|\\.|\[[^\[\]\n]*\])*)\]\((?:` + site + `)?` + address + `\)|` + site + address)
	// closed is a sentence that lacks nothing without the link behind it.
	closed = regexp.MustCompile(`(?:[.。!！?？:：…~～]["'”’」』）)]*|\p{So}\x{FE0F}?)$`)
	// marks are what Markdown would take for more than a sign in the name of a room.
	marks = regexp.MustCompile("[\\\\`*_\\[\\]<>#|~!]")
)

// found is a link to a room in a line, from one byte to another.
type found struct {
	from, to int
	words    string
	marked   bool // it is Markdown, and not an address by itself
	room     uuid.UUID
}

func linksIn(line string) []found {
	var all []found
	for _, at := range link.FindAllStringSubmatchIndex(line, -1) {
		f := found{from: at[0], to: at[1], marked: at[2] >= 0}
		id := at[4:6]
		if f.marked {
			f.words = line[at[2]:at[3]]
		} else if id = at[6:8]; f.to < len(line) && strings.ContainsRune("/?#-_%", rune(line[f.to])) {
			continue // the page is another one
		}
		if room, err := uuid.Parse(line[id[0]:id[1]]); err == nil {
			f.room = room
			all = append(all, f)
		}
	}
	return all
}

// lines are those of a text, and which of them are words and not code.
func lines(text string) (all []string, said []bool) {
	all, open := strings.Split(text, "\n"), ""
	said = make([]bool, len(all))
	for i, l := range all {
		switch f := fence(l); {
		case open == "" && f != "":
			open = f
		case open == "":
			said[i] = true
		case f != "" && strings.HasPrefix(f, open) && strings.TrimSpace(l) == f:
			open = ""
		}
	}
	return all, said
}

// topics are what those rooms are called that a text links and that there are.
func topics(ctx context.Context, q *dbq.Queries, text string) (map[uuid.UUID]string, error) {
	var ids []uuid.UUID
	all, said := lines(text)
	for i, l := range all {
		if !said[i] {
			continue
		}
		for _, f := range linksIn(l) {
			ids = append(ids, f.room)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.TopicsOfRooms(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("what the linked rooms are called: %w", err)
	}
	known := make(map[uuid.UUID]string, len(rows))
	for _, r := range rows {
		known[r.ID] = r.Topic
	}
	return known, nil
}

// roomsAt is what the address of a room begins with; empty when nobody has said where the
// Web UI is.
func (s *Service) roomsAt() string {
	if s.PublicURL == "" {
		return ""
	}
	return strings.TrimSuffix(s.PublicURL, "/") + "/rooms/"
}

// secretsAt is the same for the page where the user enters a secret.
func (s *Service) secretsAt() string {
	if s.PublicURL == "" {
		return ""
	}
	return strings.TrimSuffix(s.PublicURL, "/") + "/secrets/"
}

// entry is the page of a secret that what the core says ends with, and what it says without
// that.
func (s *Service) entry(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, text string) (string, []Door, error) {
	without, last, found := strings.Cut(text, "\n")
	if at := s.secretsAt(); !found || at == "" || !strings.HasPrefix(last, at) {
		return "", nil, nil
	}
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil {
		return "", nil, err
	}
	return without, []Door{{Label: words(a.Language, sayEnter, a.Name, ""), URL: last}}, nil
}

// addressed has the links to rooms lead to where the Web UI is now: what an agent was given
// may be of a domain that was left, and has none where nobody has said one. Without one only
// the words are left, since nothing there could be opened.
func (s *Service) addressed(ctx context.Context, q *dbq.Queries, text string) (string, error) {
	known, err := topics(ctx, q, text)
	if err != nil || len(known) == 0 {
		return text, err
	}
	at := s.roomsAt()
	all, said := lines(text)
	for i, l := range all {
		if !said[i] {
			continue
		}
		var out strings.Builder
		done := 0
		for _, f := range linksIn(l) {
			if _, ok := known[f.room]; !ok || at == "" && !f.marked {
				continue
			}
			out.WriteString(l[done:f.from])
			switch to := at + f.room.String(); {
			case at == "":
				out.WriteString(f.words)
			case f.marked:
				out.WriteString("[" + f.words + "](" + to + ")")
			default:
				out.WriteString(to)
			}
			done = f.to
		}
		all[i] = out.String() + l[done:]
	}
	return strings.Join(all, "\n"), nil
}

// doors are the rooms that a message ends with, each on a line of its own or the last one
// behind a whole sentence, and what the message says without them. All others stay where
// they are, since a button stands below all of it.
func (s *Service) doors(ctx context.Context, q *dbq.Queries, r dbq.ImAccount, text string) (string, []Door, error) {
	at := s.roomsAt()
	if at == "" {
		return "", nil, nil
	}
	known, err := topics(ctx, q, text)
	if err != nil || len(known) == 0 {
		return "", nil, err
	}
	a, err := q.AgentOnIM(ctx, r.AgentID)
	if err != nil {
		return "", nil, err
	}
	all, said := lines(text)
	var doors []Door
	var names []string
	for i := len(all) - 1; i >= 0; i-- {
		line := strings.TrimRight(all[i], " \t")
		links := linksIn(line)
		if line != "" && (!said[i] || len(links) == 0) {
			break
		}
		if line == "" {
			continue
		}
		f := links[len(links)-1]
		topic, before := known[f.room], strings.TrimRight(line[:f.from], " \t")
		if topic == "" || strings.Trim(line[f.to:], ".。") != "" || before != "" && !closed.MatchString(before) {
			break
		}
		doors = append(doors, Door{Label: words(a.Language, sayOpen, "", topic), URL: at + f.room.String()})
		names = append(names, marks.ReplaceAllString(topic, `\$0`))
		all = append(all[:i], before)
		if before != "" {
			break
		}
	}
	slices.Reverse(doors)
	slices.Reverse(names)
	without := strings.TrimRight(strings.Join(all, "\n"), " \t\n")
	if without == "" {
		without = strings.Join(names, "\n") // no platform takes buttons without a word
	}
	return without, doors, nil
}
