package skills

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.yaml.in/yaml/v3"

	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/daemon"
)

// Why a directory was not taken. The words for the agent are in internal/prompt, and
// those for the user in the Web UI.
const (
	WhyName        = "name"
	WhyLink        = "link"         // Detail is where in it, or empty for itself
	WhyNoManifest  = "no_manifest"  // there is no SKILL.md in it
	WhyFront       = "front"        // Detail is what the reader says of it
	WhyOtherName   = "other_name"   // Detail is the name in SKILL.md
	WhyUndescribed = "undescribed"  // without a description
	WhyLong        = "long"         // the description is
	WhyMany        = "many"         // files and directories
	WhyBig         = "big"          // all of them together
	WhyUnreadable  = "unreadable"   // Detail is where in it
	WhyFull        = "full"         // there are MaxSkills
	WhyNotPutBack  = "not_put_back" // it is kept, but cannot be written there
)

// Refused is a directory in ~/skills/ that is no Skill as it is now. What was kept of
// it before stays.
type Refused struct {
	Name   string    `json:"name"`
	Why    string    `json:"why"`
	Detail string    `json:"detail,omitempty"`
	Since  time.Time `json:"since"`
}

// Error lets a Refused end the look at one directory.
func (r Refused) Error() string { return "refused: " + r.Why }

const (
	// maxFront is how much of a SKILL.md there may be before the end of its head.
	maxFront = 64 << 10
	// maxPath is how long a path within a Skill may be, and maxDetail how much is
	// told of what is wrong, both in characters.
	maxPath   = 500
	maxDetail = 200
	// maxRefused is how many of the directories that were not taken are told of.
	maxRefused = 100
	// atOnce is how many directories are looked at at a time. A machine may be far
	// away, and each listing goes there and back.
	atOnce = 8
)

// errMoving means that something went away while it was looked at. The next look finds
// it settled.
var errMoving = errors.New("it is being changed")

// base is the last part of the path a machine gives, which alone is used of it.
func base(f space.File) string { return path.Base(f.Path) }

func modified(f space.File) int64 {
	if f.ModifiedAt.IsZero() {
		return 0
	}
	return f.ModifiedAt.UnixNano()
}

var namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func brief(s string) string {
	s = space.Clean(s)
	if r := []rune(s); len(r) > maxDetail {
		return string(r[:maxDetail]) + "…"
	}
	return s
}

// found is a directory that may be a Skill.
type found struct {
	name, description string
	files             map[string]space.File
}

// scan looks at what is there now and keeps what is new. It returns the directories
// that were not taken.
func (l *look) scan(ctx context.Context) ([]Refused, error) {
	entries, cut, err := l.List(ctx, l.space, Root)
	if err != nil && !errors.Is(err, space.ErrMissing) {
		return nil, err
	}
	var refused []Refused
	present := map[string]bool{}
	var names []string
	for _, f := range entries {
		name := base(f)
		// What is hidden, and a file beside the Skills, is nobody's mistake.
		if name == "/" || strings.HasPrefix(name, ".") || present[name] || !f.Dir && !f.Link {
			continue
		}
		present[name] = true
		switch {
		case slices.Contains(l.Pending, name): // it is not all there
		case len(name) > MaxName || !namePattern.MatchString(name):
			refused = append(refused, Refused{Name: brief(name), Why: WhyName})
		case f.Link:
			refused = append(refused, Refused{Name: name, Why: WhyLink})
		default:
			names = append(names, name)
		}
	}
	for name, v := range l.saved {
		// Of a very long listing the end is missing, and maybe with it this one.
		if !v.deleted && !present[name] && !cut && !slices.Contains(l.Pending, name) {
			if err := l.write(ctx, name, version{number: v.number + 1, description: v.description, deleted: true}, nil); err != nil {
				return nil, err
			}
		}
	}
	// Those that are kept come first: a new one never takes the place of one.
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(l.isNew(a), l.isNew(b)), strings.Compare(a, b))
	})
	for _, name := range names[min(len(names), MaxSkills):] {
		refused = append(refused, Refused{Name: name, Why: WhyFull})
	}
	names = names[:min(len(names), MaxSkills)]

	looked := make([]found, len(names))
	failed := make([]error, len(names))
	var all sync.WaitGroup
	room := make(chan struct{}, atOnce)
	for i, name := range names {
		room <- struct{}{}
		all.Go(func() {
			defer func() { <-room }()
			looked[i], failed[i] = l.walk(ctx, name)
		})
	}
	all.Wait()
	var first []Refused // these matter more than any that is merely called wrong
	for i, name := range names {
		err := failed[i]
		if err == nil {
			err = l.keep(ctx, looked[i])
		}
		if no, ok := errors.AsType[Refused](err); ok {
			no.Name, no.Detail = name, brief(no.Detail)
			first = append(first, no)
		} else if err != nil && !errors.Is(err, errMoving) {
			return nil, err
		}
	}
	refused = append(first, refused...)
	return refused[:min(len(refused), maxRefused)], nil
}

func (l *look) isNew(name string) int {
	if v, ok := l.saved[name]; ok && !v.deleted {
		return 0
	}
	return 1
}

// spoilt turns what a machine said about one directory into why that is not taken.
// Anything that is wrong with the whole machine stays an error.
func spoilt(err error, at string) error {
	if errors.Is(err, space.ErrMissing) {
		return errMoving
	}
	if _, ok := errors.AsType[*space.InvalidError](err); ok {
		return Refused{Why: WhyUnreadable, Detail: at}
	}
	return err
}

// walk lists a directory with all that is in it, and reads the head of its SKILL.md if
// that is not as it was.
func (l *look) walk(ctx context.Context, name string) (found, error) {
	f := found{name: name, files: map[string]space.File{}}
	seen, size := map[string]bool{}, int64(0)
	for dirs := []string{""}; len(dirs) > 0; dirs = dirs[1:] {
		entries, cut, err := l.List(ctx, l.space, path.Join(Root, name, dirs[0]))
		if err != nil {
			return f, spoilt(err, dirs[0])
		}
		if cut {
			return f, Refused{Why: WhyMany}
		}
		for _, e := range entries {
			last := base(e)
			if strings.HasPrefix(last, daemon.Unfinished) {
				continue // it is being written now
			}
			at := path.Join(dirs[0], last)
			// A name that is no text came changed, and nothing could be read by it.
			if last == "." || last == ".." || last == "/" || strings.ContainsRune(last, '\uFFFD') || seen[at] || utf8.RuneCountInString(at) > maxPath {
				return f, Refused{Why: WhyUnreadable, Detail: at}
			}
			if seen[at] = true; len(seen) > MaxEntries {
				return f, Refused{Why: WhyMany}
			}
			switch {
			case e.Link:
				return f, Refused{Why: WhyLink, Detail: at}
			case e.Dir:
				dirs = append(dirs, at)
			default:
				if size += min(e.Size, MaxBytes+1); size > MaxBytes {
					return f, Refused{Why: WhyBig}
				}
				f.files[at] = e
			}
		}
	}
	manifest, ok := f.files[Manifest]
	if !ok {
		return f, Refused{Why: WhyNoManifest}
	}
	was := l.saved[name]
	if k, ok := was.files[Manifest]; ok && k.is(manifest) {
		f.description = was.description
		return f, nil
	}
	_, r, err := l.OpenFile(ctx, l.space, path.Join(Root, name, Manifest), 0, maxFront)
	if err != nil {
		return f, spoilt(err, Manifest)
	}
	defer func() { _ = r.Close() }()
	text, err := io.ReadAll(io.LimitReader(r, maxFront))
	if err != nil {
		return f, spoilt(err, Manifest)
	}
	f.description, err = head(name, string(text))
	return f, err
}

// is reports whether a file is still as it was kept, as far as can be told without
// reading it.
func (k kept) is(f space.File) bool {
	return k.modified != 0 && k.modified == modified(f) && k.size == f.Size && k.mode == int32(f.Mode&0o777) //nolint:gosec // permission bits
}

// head reads what a SKILL.md begins with: YAML between two lines of three dashes. What
// else than a name and a description is there is the agent's own affair.
func head(name, text string) (string, error) {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\uFEFF"), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	dashes := func(l string) bool { return strings.TrimRight(l, " \t") == "---" }
	end := slices.IndexFunc(lines[1:], dashes)
	if !dashes(lines[0]) || end < 0 {
		return "", Refused{Why: WhyFront}
	}
	var is struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:1+end], "\n")), &is); err != nil {
		return "", Refused{Why: WhyFront, Detail: strings.Join(strings.Fields(err.Error()), " ")}
	}
	description := strings.TrimSpace(space.Clean(is.Description))
	switch {
	case is.Name != name:
		return "", Refused{Why: WhyOtherName, Detail: is.Name}
	case description == "":
		return "", Refused{Why: WhyUndescribed}
	case utf8.RuneCountInString(description) > MaxDescription:
		return "", Refused{Why: WhyLong}
	}
	return description, nil
}

// keep stores what is new in a directory, and writes down a version if anything is.
func (l *look) keep(ctx context.Context, f found) error {
	was := l.saved[f.name]
	now := version{number: was.number + 1, description: f.description, files: map[string]kept{}}
	same, touched := !was.deleted && was.number > 0 && was.description == f.description && len(was.files) == len(f.files), false
	var fresh []uuid.UUID
	left := int64(MaxBytes)
	for _, at := range slices.Sorted(maps.Keys(f.files)) {
		file := f.files[at]
		before, had := was.files[at]
		k := before
		if !had || !before.is(file) {
			taken, err := l.take(ctx, f.name, at, left)
			if err != nil {
				return err
			}
			k = kept{id: taken.id, mode: int32(file.Mode & 0o777), modified: modified(file), size: taken.size, sum: taken.sum} //nolint:gosec // permission bits
			if had && before.sum == k.sum {
				k.id = before.id // and what was taken just now is cleared away
			} else {
				fresh = append(fresh, k.id)
			}
		}
		if left -= k.size; left < 0 {
			return Refused{Why: WhyBig}
		}
		same = same && had && k.id == before.id && k.mode == before.mode
		touched = touched || k.modified != before.modified
		now.files[at] = k
	}
	if !same {
		return l.write(ctx, f.name, now, fresh)
	}
	if !touched {
		return nil
	}
	p := dbq.TouchSkillFilesParams{AgentID: l.agent, Name: f.name, Version: was.number}
	for at, k := range now.files {
		p.Paths, p.Modified = append(p.Paths, at), append(p.Modified, k.modified)
	}
	return dbq.New(l.Pool).TouchSkillFiles(ctx, p)
}

// bounded reads no more than there is room for, whatever a file was said to have.
type bounded struct {
	io.Reader
	left int64
}

func (b *bounded) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if b.left -= int64(n); b.left < 0 {
		return 0, Refused{Why: WhyBig}
	}
	return n, err
}

func (l *look) take(ctx context.Context, name, at string, most int64) (kept, error) {
	_, r, err := l.OpenFile(ctx, l.space, path.Join(Root, name, at), 0, most+1)
	if err != nil {
		return kept{}, spoilt(err, at)
	}
	defer func() { _ = r.Close() }()
	sum := sha256.New()
	f, err := l.Files.Take(ctx, path.Base(at), -1, io.TeeReader(&bounded{r, most}, sum))
	if errors.Is(err, files.ErrTooBig) {
		return kept{}, Refused{Why: WhyBig}
	}
	if err != nil {
		return kept{}, spoilt(err, at)
	}
	return kept{id: f.ID, size: f.Size, sum: string(sum.Sum(nil))}, nil
}

// write adds a version. The files that are new in it are kept from then on.
func (l *look) write(ctx context.Context, name string, v version, fresh []uuid.UUID) error {
	err := db.InTx(ctx, l.Pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if n, err := q.KeepFiles(ctx, dbq.KeepFilesParams{Ids: fresh}); err != nil {
			return err
		} else if n != int64(len(fresh)) {
			return files.ErrNone
		}
		err := q.InsertSkill(ctx, dbq.InsertSkillParams{AgentID: l.agent, Name: name, Version: v.number, Description: v.description, Deleted: v.deleted, Now: l.Clock.Now()})
		if err != nil || v.deleted {
			return err
		}
		p := dbq.InsertSkillFilesParams{AgentID: l.agent, Name: name, Version: v.number}
		for at, k := range v.files {
			p.Paths, p.FileIds = append(p.Paths, at), append(p.FileIds, k.id)
			p.Modes, p.Modified = append(p.Modes, k.mode), append(p.Modified, k.modified)
		}
		return q.InsertSkillFiles(ctx, p)
	})
	if err != nil {
		return fmt.Errorf("write down a skill of agent %s: %w", l.agent, err)
	}
	l.saved[name] = v
	return nil
}
