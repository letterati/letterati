package skills

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/space"
)

// Skill is one as an agent has it before it.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Standing is how the Skills of an agent stand, as the last looks have found them.
type Standing struct {
	// Skills are by name.
	Skills  []Skill
	Refused []Refused
	// Machine is the one they are on; empty until a look went through there. PutBack
	// are those it was given, and Blocked those it was not, since there was something
	// else of that name.
	Machine          string
	PutBack, Blocked []string
}

// Current reads it.
func Current(ctx context.Context, db dbq.DBTX, agent uuid.UUID) (Standing, error) {
	rows, err := dbq.New(db).LatestSkills(ctx, agent)
	if err != nil {
		return Standing{}, fmt.Errorf("read the skills of %s: %w", agent, err)
	}
	var out Standing
	for _, r := range rows {
		if !r.Deleted {
			out.Skills = append(out.Skills, Skill{r.Name, r.Description})
		}
	}
	st, err := read(ctx, db, agent)
	if err != nil {
		return Standing{}, err
	}
	out.Refused = st.refused
	if st.Settled {
		out.Machine, out.PutBack, out.Blocked = st.ID, st.PutBack, st.Blocked
	}
	return out, nil
}

// Known is what an agent was told of its Skills in a conversation.
type Known struct {
	Skills []Skill `json:"skills,omitempty"`
	// Refused are those directories, without how long they have been so.
	Refused []Refused `json:"refused,omitempty"`
	Machine string    `json:"machine,omitempty"`
}

// Fresh is what an agent knows that is shown the list for the first time in a
// conversation: of what came before that it need not be told, but for what is still
// not taken.
func (s Standing) Fresh() Known { return Known{Skills: s.Skills, Machine: s.Machine} }

// News is what an agent is still to be told.
type News struct {
	New, Changed     []Skill
	Gone             []string
	Refused          []Refused
	PutBack, Blocked []string
}

// Listed reports whether the list has changed, and Troubled whether there is
// something else to tell.
func (n News) Listed() bool { return len(n.New)+len(n.Changed)+len(n.Gone) > 0 }
func (n News) Troubled() bool {
	return len(n.Refused)+len(n.PutBack)+len(n.Blocked) > 0
}

// News is what has changed since then, and what the agent knows once it was told.
func (k Known) News(now Standing) (News, Known) {
	var n News
	for _, s := range now.Skills {
		i := slices.IndexFunc(k.Skills, func(o Skill) bool { return o.Name == s.Name })
		if i < 0 {
			n.New = append(n.New, s)
		} else if k.Skills[i] != s {
			n.Changed = append(n.Changed, s)
		}
	}
	for _, s := range k.Skills {
		if !slices.ContainsFunc(now.Skills, func(o Skill) bool { return o.Name == s.Name }) {
			n.Gone = append(n.Gone, s.Name)
		}
	}
	next := Known{Skills: now.Skills, Machine: now.Machine}
	for _, r := range now.Refused {
		r.Since = time.Time{}
		if !slices.Contains(k.Refused, r) {
			n.Refused = append(n.Refused, r)
		}
		next.Refused = append(next.Refused, r)
	}
	if now.Machine != k.Machine {
		n.PutBack, n.Blocked = now.PutBack, now.Blocked
	}
	return n, next
}

// Version is a Skill after one change.
type Version struct {
	Name, Description string
	Version           int
	Deleted           bool
	At                time.Time
	// Changes are the files that are not as they were in the version before. Only Versions
	// tells them, and none of one that was deleted.
	Changes []FileChange
}

// FileChange is what became of a file: Was says that it was there before, and Is that it is
// there now.
type FileChange struct {
	Path    string
	Was, Is bool
}

func versions(rows []dbq.Skill) []Version {
	out := make([]Version, len(rows))
	for i, r := range rows {
		out[i] = Version{Name: r.Name, Description: r.Description, Version: int(r.Version), Deleted: r.Deleted, At: r.CreatedAt}
	}
	return out
}

// All is what the user sees of the Skills of an agent.
type All struct {
	// Skills are as they are now, by name, and those that are deleted among them.
	Skills  []Version
	Refused []Refused
	// Problem is why the last look came to nothing; empty when it did not. Tried is
	// when that was, and Done when one last went through; zero when never.
	Problem     string
	Tried, Done time.Time
}

// All reads it.
func (s *Store) All(ctx context.Context, agent uuid.UUID) (All, error) {
	q := dbq.New(s.Pool)
	rows, err := q.LatestSkills(ctx, agent)
	if err != nil {
		return All{}, fmt.Errorf("read the skills of %s: %w", agent, err)
	}
	out := All{Skills: versions(rows)}
	row, err := q.GetSkillSync(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return All{}, fmt.Errorf("read how the skills of %s stand: %w", agent, err)
	}
	st, err := decode(row)
	if err != nil {
		return All{}, err
	}
	out.Refused, out.Problem, out.Tried = st.refused, row.Problem, row.TriedAt
	if row.DoneAt != nil {
		out.Done = *row.DoneAt
	}
	return out, nil
}

// Versions returns all there were of a Skill, the newest first.
func (s *Store) Versions(ctx context.Context, agent uuid.UUID, name string) ([]Version, error) {
	rows, err := dbq.New(s.Pool).SkillVersions(ctx, dbq.SkillVersionsParams{AgentID: agent, Name: name})
	if err != nil {
		return nil, fmt.Errorf("read the versions of a skill of %s: %w", agent, err)
	}
	all, err := dbq.New(s.Pool).SkillVersionFiles(ctx, dbq.SkillVersionFilesParams{AgentID: agent, Name: name})
	if err != nil {
		return nil, fmt.Errorf("read what was in a skill of %s: %w", agent, err)
	}
	in := map[int32][]dbq.SkillVersionFilesRow{}
	for _, f := range all {
		in[f.Version] = append(in[f.Version], f)
	}
	out := versions(rows)
	for i := range out {
		if !out[i].Deleted {
			out[i].Changes = changes(in[rows[i].Version-1], in[rows[i].Version])
		}
	}
	return out, nil
}

// changes are the files that differ between two versions, by their path.
func changes(was, now []dbq.SkillVersionFilesRow) (out []FileChange) {
	before := map[string]dbq.SkillVersionFilesRow{}
	for _, f := range was {
		before[f.Path] = f
	}
	for _, f := range now {
		old, there := before[f.Path]
		if !there || old.FileID != f.FileID || old.Mode != f.Mode {
			out = append(out, FileChange{f.Path, there, true})
		}
		delete(before, f.Path)
	}
	for path := range before {
		out = append(out, FileChange{path, true, false})
	}
	slices.SortFunc(out, func(a, b FileChange) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// File is a file of a version.
type File struct {
	ID   uuid.UUID
	Path string
	Size int64
}

// maxText is how much of a SKILL.md the user is shown, in bytes. All of it is there to
// be downloaded.
const maxText = 256 << 10

// Content is what is in a version: the text of its SKILL.md, of which Cut says that
// there is more, and all of its files, that one among them.
type Content struct {
	Text  string
	Cut   bool
	Files []File
}

// Content reads it; files.ErrNone when there is no such version.
func (s *Store) Content(ctx context.Context, agent uuid.UUID, name string, number int32) (Content, error) {
	rows, err := dbq.New(s.Pool).GetSkillFiles(ctx, dbq.GetSkillFilesParams{AgentID: agent, Name: name, Version: number})
	if err != nil {
		return Content{}, fmt.Errorf("read a skill of %s: %w", agent, err)
	}
	if len(rows) == 0 {
		return Content{}, files.ErrNone
	}
	var out Content
	for _, r := range rows {
		out.Files = append(out.Files, File{r.FileID, r.Path, r.Size})
		if r.Path != Manifest {
			continue
		}
		body, err := s.Files.Open(ctx, r.FileID)
		if err != nil {
			return Content{}, err
		}
		text, err := io.ReadAll(io.LimitReader(body, maxText))
		_ = body.Close()
		if err != nil {
			return Content{}, err
		}
		out.Text, out.Cut = strings.TrimSuffix(space.Clean(string(text)), "\uFFFD"), r.Size > maxText
	}
	return out, nil
}
