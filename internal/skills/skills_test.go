package skills_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/space/spacetest"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/tests3"
)

// entry is what a fake machine has at a path.
type entry struct {
	data      string
	mode      uint32
	at        int64
	dir, link bool
	// size is what the machine says instead of the truth.
	size int64
}

// fake is a machine that does what a test wants, above all what none should. Paths in it
// are without the ~/ before them.
type fake struct {
	mu    sync.Mutex
	files map[string]entry
	now   int64
	// before is asked before each call, and may fail it.
	before func(what, path string) error
	// list stands in for a listing.
	list  func(path string) ([]space.File, bool)
	asked []string
}

func newFake() *fake { return &fake{files: map[string]entry{}, now: 1} }

func (f *fake) call(what, at string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, what+" "+at)
	if f.before != nil {
		return f.before(what, at)
	}
	return nil
}

func (f *fake) List(_ context.Context, _ uuid.UUID, at string) ([]space.File, bool, error) {
	at = strings.TrimPrefix(at, "~/")
	if err := f.call("list", at); err != nil {
		return nil, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.list != nil {
		if out, more := f.list(at); out != nil {
			return out, more, nil
		}
	}
	found := map[string]space.File{}
	for p, e := range f.files {
		rest, ok := strings.CutPrefix(p, at+"/")
		if !ok {
			continue
		}
		name, _, deeper := strings.Cut(rest, "/")
		if deeper {
			found[name] = space.File{Path: "/home/test/" + at + "/" + name, Dir: true, Mode: 0o755}
		} else {
			found[name] = e.file("/home/test/" + p)
		}
	}
	if _, there := f.files[at]; !there && len(found) == 0 {
		return nil, false, space.ErrMissing
	}
	return slices.SortedFunc(maps.Values(found), func(a, b space.File) int { return strings.Compare(a.Path, b.Path) }), false, nil
}

func (e entry) file(at string) space.File {
	size := int64(len(e.data))
	if e.size != 0 {
		size = e.size
	}
	return space.File{Path: at, Size: size, Dir: e.dir, Link: e.link, Mode: e.mode, ModifiedAt: time.Unix(0, e.at)}
}

func (f *fake) OpenFile(_ context.Context, _ uuid.UUID, at string, offset, limit int64) (space.File, io.ReadCloser, error) {
	at = strings.TrimPrefix(at, "~/")
	if err := f.call("open", at); err != nil {
		return space.File{}, nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.files[at]
	if !ok {
		return space.File{}, nil, space.ErrMissing
	}
	rest := e.data[min(offset, int64(len(e.data))):]
	if limit > 0 && e.size == 0 { // a machine that lies of the size sends what it likes, too
		rest = rest[:min(limit, int64(len(rest)))]
	}
	return e.file("/home/test/" + at), io.NopCloser(strings.NewReader(rest)), nil
}

func (f *fake) WriteFile(_ context.Context, _ uuid.UUID, at string, data io.Reader, mode uint32, create bool) (space.File, error) {
	at = strings.TrimPrefix(at, "~/")
	if err := f.call("write", at); err != nil {
		return space.File{}, err
	}
	b, err := io.ReadAll(data)
	if err != nil {
		return space.File{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, there := f.files[at]; there && create {
		return space.File{}, space.ErrFileExists
	}
	f.now++
	e := entry{data: string(b), mode: mode, at: f.now}
	f.files[at] = e
	return e.file("/home/test/" + at), nil
}

// put writes a file as the agent does.
func (f *fake) put(at, data string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now++
	f.files["skills/"+at] = entry{data: data, mode: 0o644, at: f.now}
}

// skill writes one that is right.
func (f *fake) skill(name, description string) { f.put(name+"/SKILL.md", manifest(name, description)) }

func manifest(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\nDo it.\n"
}

func (f *fake) remove(prefix string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	maps.DeleteFunc(f.files, func(p string, _ entry) bool { return strings.HasPrefix(p, prefix) })
}

// since returns what was asked of the machine since the last time.
func (f *fake) since() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.asked
	f.asked = nil
	return out
}

// desk is an agent with a store and a fake machine.
type desk struct {
	*skills.Store
	t      *testing.T
	pool   *pgxpool.Pool
	clock  *clock.Fake
	bucket tests3.Bucket
	agent  uuid.UUID
	on     *fake
	log    *bytes.Buffer
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	t.Parallel()
	d := &desk{t: t, pool: testpg.Pool(t), clock: clock.NewFake(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)), on: newFake(), log: &bytes.Buffer{}}
	d.agent = (&spacetest.Fixture{T: t, Pool: d.pool}).NewAgent()
	d.core()
	return d
}

// core starts anew, with nothing in memory.
func (d *desk) core() {
	var kept *files.Store
	if d.Store != nil {
		kept = d.Files
	} else {
		kept, d.bucket = tests3.Files(d.t, d.pool, d.clock, 50<<20)
	}
	d.Store = skills.New(skills.Options{Pool: d.pool, Clock: d.clock, Log: slog.New(slog.NewTextHandler(d.log, nil)), Files: kept, Machine: func(uuid.UUID) skills.Machine { return d.on }})
}

func (d *desk) sync() {
	d.t.Helper()
	d.clock.Advance(time.Minute)
	if err := d.Sync(d.t.Context(), d.agent, uuid.New()); err != nil {
		d.t.Fatal(err)
	}
}

// says tells the Skills in short: name:version, deleted ones with a cross.
func (d *desk) says() string {
	d.t.Helper()
	all, err := d.All(d.t.Context(), d.agent)
	if err != nil {
		d.t.Fatal(err)
	}
	var out []string
	for _, s := range all.Skills {
		one := fmt.Sprintf("%s:%d", s.Name, s.Version)
		if s.Deleted {
			one += "x"
		}
		out = append(out, one)
	}
	for _, r := range all.Refused {
		out = append(out, r.Name+"!"+r.Why)
	}
	return strings.Join(out, " ")
}

func (d *desk) want(want string) {
	d.t.Helper()
	if got := d.says(); got != want {
		d.t.Fatalf("there is %q, want %q", got, want)
	}
}

func (d *desk) count(sql string, args ...any) int {
	d.t.Helper()
	var n int
	if err := d.pool.QueryRow(d.t.Context(), sql, args...).Scan(&n); err != nil {
		d.t.Fatal(err)
	}
	return n
}

func TestEveryChangeIsAVersion(t *testing.T) {
	d := newDesk(t)
	d.sync() // without the directory
	d.want("")
	d.on.skill("bake-bread", "How to bake.")
	d.on.put("bake-bread/scripts/knead.sh", "knead")
	d.on.put("notes.txt", "a file beside them is nobody's mistake")
	d.on.put(".cache/x", "and nor is what is hidden")
	d.sync()
	d.want("bake-bread:1")
	// Nothing is read again that is as it was.
	d.on.since()
	d.sync()
	if got := d.on.since(); slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "open skills/") }) {
		t.Errorf("it reads what has not changed: %v", got)
	}
	d.want("bake-bread:1")

	// Touched but the same.
	d.on.put("bake-bread/scripts/knead.sh", "knead")
	d.sync()
	d.want("bake-bread:1")
	d.on.since()
	d.sync()
	if got := d.on.since(); slices.Contains(got, "open skills/bake-bread/scripts/knead.sh") {
		t.Error("it reads what it has read since it was touched")
	}

	// A file, its mode, its name, the description.
	d.on.put("bake-bread/scripts/knead.sh", "knead longer")
	d.sync()
	d.want("bake-bread:2")
	d.on.files["skills/bake-bread/scripts/knead.sh"] = entry{data: "knead longer", mode: 0o755, at: 99}
	d.sync()
	d.want("bake-bread:3")
	d.on.remove("skills/bake-bread/scripts")
	d.on.put("bake-bread/knead.sh", "knead longer")
	d.sync()
	d.want("bake-bread:4")
	d.on.skill("bake-bread", "How to bake bread.")
	d.sync()
	d.want("bake-bread:5")

	d.on.remove("skills/bake-bread")
	d.on.skill("water-plants", "Which wants how much.")
	d.sync()
	d.want("bake-bread:6x water-plants:1")
	d.on.skill("bake-bread", "Anew.")
	d.sync()
	d.want("bake-bread:7 water-plants:1")

	all, err := d.Versions(t.Context(), d.agent, "bake-bread")
	if err != nil || len(all) != 7 || all[0].Version != 7 || !all[1].Deleted || all[1].Description != "How to bake bread." || all[6].Description != "How to bake." {
		t.Fatalf("the versions are %+v %v", all, err)
	}
	first, err := d.Content(t.Context(), d.agent, "bake-bread", 1)
	if err != nil || first.Text != manifest("bake-bread", "How to bake.") || first.Cut || len(first.Files) != 2 || first.Files[1].Path != "scripts/knead.sh" || first.Files[1].Size != 5 {
		t.Errorf("the first version is %+v %v", first, err)
	}
	if _, err := d.Content(t.Context(), d.agent, "bake-bread", 6); !errors.Is(err, files.ErrNone) {
		t.Errorf("a deleted one has contents: %v", err)
	}
	if _, err := d.Content(t.Context(), uuid.New(), "bake-bread", 1); !errors.Is(err, files.ErrNone) {
		t.Errorf("another agent has it: %v", err)
	}

	// None of its files is reached by a number, neither by this agent nor any other.
	for number := range int64(d.count("SELECT count(*) FROM files") + 5) {
		if f, err := d.Files.For(t.Context(), d.pool, d.agent, number); err == nil {
			t.Errorf("the agent has %+v by its number", f)
		}
	}
	// And they stay when what nobody has is cleared away.
	d.clock.Advance(1000 * time.Hour)
	if err := d.Files.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := d.count("SELECT count(*) FROM files WHERE id NOT IN (SELECT file_id FROM skill_files)"); n != 0 {
		t.Errorf("%d files are left over", n)
	}
	if c, err := d.Content(t.Context(), d.agent, "bake-bread", 3); err != nil || c.Text == "" {
		t.Errorf("a version is gone: %v", err)
	}
	for _, secret := range []string{"bake", "knead", "water"} {
		if strings.Contains(d.log.String(), secret) {
			t.Errorf("the log says %s", d.log)
		}
	}
}

// What is wrong with a directory concerns only that one, and what was kept of it stays.
func TestWhatIsNotTaken(t *testing.T) {
	d := newDesk(t)
	d.on.skill("good", "Good.")
	d.on.skill("was-good", "Good.")
	d.sync()
	link := entry{link: true, at: 1}
	for name, make := range map[string]func(at string){
		"Upper":               func(at string) { d.on.put(at+"/SKILL.md", manifest("Upper", "x")) },
		"-dash":               func(at string) { d.on.put(at+"/SKILL.md", manifest("-dash", "x")) },
		"two--dashes":         func(at string) { d.on.put(at+"/SKILL.md", manifest("two--dashes", "x")) },
		"a-link":              func(string) { d.on.files["skills/a-link"] = link },
		"no-manifest":         func(at string) { d.on.put(at+"/README.md", "x") },
		"front-none":          func(at string) { d.on.put(at+"/SKILL.md", "Do it.") },
		"front-open":          func(at string) { d.on.put(at+"/SKILL.md", "---\nname: front-open\n") },
		"front-yaml":          func(at string) { d.on.put(at+"/SKILL.md", "---\nname: [\n---\n") },
		"other-name":          func(at string) { d.on.put(at+"/SKILL.md", manifest("another", "x")) },
		"undescribed":         func(at string) { d.on.put(at+"/SKILL.md", "---\nname: undescribed\ndescription: \"  \"\n---\n") },
		"long":                func(at string) { d.on.skill(at, strings.Repeat("字", skills.MaxDescription+1)) },
		"link-within":         func(at string) { d.on.skill(at, "x"); d.on.files["skills/"+at+"/lib/x"] = link },
		"was-good":            func(at string) { d.on.put(at+"/SKILL.md", "broken") },
		"unreadable":          func(at string) { d.on.skill(at, "x"); d.on.put(at+"/secret", "x") },
		"unreadable-within":   func(at string) { d.on.skill(at, "x"); d.on.put(at+"/closed/x", "x") },
		"no-text":             func(at string) { d.on.skill(at, "x"); d.on.put(at+"/a\uFFFDb", "x") },
		"big":                 func(at string) { d.on.skill(at, "x"); d.on.put(at+"/x", strings.Repeat("x", skills.MaxBytes)) },
		"many":                func(at string) { d.on.skill(at, "x"); many(d.on, at) },
		"exactly-long-enough": func(at string) { d.on.skill(at, strings.Repeat("字", skills.MaxDescription)) },
	} {
		make(name)
	}
	d.on.before = func(_, at string) error {
		if at == "skills/unreadable/secret" || at == "skills/unreadable-within/closed" {
			return &space.InvalidError{Reason: "permission denied"}
		}
		return nil
	}
	d.sync()
	want := map[string]string{
		"Upper": skills.WhyName, "-dash": skills.WhyName, "two--dashes": skills.WhyName, "a-link": skills.WhyLink, "no-manifest": skills.WhyNoManifest,
		"front-none": skills.WhyFront, "front-open": skills.WhyFront, "front-yaml": skills.WhyFront, "other-name": skills.WhyOtherName, "undescribed": skills.WhyUndescribed,
		"long": skills.WhyLong, "link-within": skills.WhyLink, "was-good": skills.WhyFront, "unreadable": skills.WhyUnreadable, "unreadable-within": skills.WhyUnreadable,
		"no-text": skills.WhyUnreadable, "big": skills.WhyBig, "many": skills.WhyMany,
	}
	all, err := d.All(t.Context(), d.agent)
	if err != nil {
		t.Fatal(err)
	}
	details := map[string]string{"link-within": "lib/x", "other-name": "another", "unreadable": "secret", "unreadable-within": "closed", "no-text": "a\uFFFDb"}
	since := map[string]time.Time{}
	for _, r := range all.Refused {
		if want[r.Name] != r.Why || r.Name != "front-yaml" && details[r.Name] != r.Detail {
			t.Errorf("%s: %s %q, want %s %q", r.Name, r.Why, r.Detail, want[r.Name], details[r.Name])
		}
		if r.Name == "front-yaml" && r.Detail == "" {
			t.Error("it does not say what is wrong with the YAML")
		}
		since[r.Name] = r.Since
		delete(want, r.Name)
	}
	if len(want) > 0 {
		t.Errorf("nothing is said of %v", want)
	}
	var names []string
	for _, s := range all.Skills {
		names = append(names, fmt.Sprintf("%s:%d", s.Name, s.Version))
	}
	if got := strings.Join(names, " "); got != "exactly-long-enough:1 good:1 was-good:1" {
		t.Errorf("there is %s", got)
	}
	if c, err := d.Content(t.Context(), d.agent, "was-good", 1); err != nil || !strings.Contains(c.Text, "Good.") {
		t.Errorf("what was kept of it is gone: %v", err)
	}

	// How long it has been so, and that it is taken once it is put right.
	d.on.skill("no-manifest", "Now there is.")
	d.on.put("other-name/SKILL.md", "---\nname: other-name\n---\n") // wrong in another way
	d.sync()
	if all, err = d.All(t.Context(), d.agent); err != nil {
		t.Fatal(err)
	}
	for _, r := range all.Refused {
		switch r.Name {
		case "no-manifest":
			t.Error("it is still not taken")
		case "other-name":
			if r.Why != skills.WhyUndescribed || !r.Since.After(since[r.Name]) {
				t.Errorf("it says %+v", r)
			}
		default:
			if !r.Since.Equal(since[r.Name]) {
				t.Errorf("%s: since %s, it was %s", r.Name, r.Since, since[r.Name])
			}
		}
	}
	d.clock.Advance(1000 * time.Hour)
	if err := d.Files.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := d.count("SELECT count(*) FROM files WHERE id NOT IN (SELECT file_id FROM skill_files)"); n != 0 {
		t.Errorf("%d files of what was not taken are left over", n)
	}
}

func many(f *fake, at string) {
	for i := range skills.MaxEntries {
		f.put(fmt.Sprintf("%s/x/%d", at, i), "x")
	}
}

// A machine may say anything.
func TestAMachineLies(t *testing.T) {
	d := newDesk(t)
	d.on.skill("good", "Good.")
	d.on.skill("liar", "x")
	d.on.files["skills/liar/big"] = entry{data: strings.Repeat("x", skills.MaxBytes+2), mode: 0o644, at: 1, size: 3}
	dir := func(at string) space.File { return space.File{Path: at, Dir: true} }
	file := func(at string) space.File {
		return space.File{Path: at, Size: 1, Mode: 0o644, ModifiedAt: time.Unix(1, 0)}
	}
	d.on.list = func(at string) ([]space.File, bool) {
		switch at {
		case "skills":
			return []space.File{dir("/etc/.."), dir("/"), dir(""), dir("skills/good"), dir("x/good"), dir("x/liar"), dir("x/up"), dir("x/twice"), dir("x/deep"), dir("x/cut"), dir("x/huge"), dir("a\nb")}, false
		case "skills/up":
			return []space.File{file("SKILL.md"), file("/a/..")}, false
		case "skills/twice":
			return []space.File{file("SKILL.md"), file("a/SKILL.md")}, false
		case "skills/cut":
			return []space.File{file("SKILL.md")}, true
		case "skills/huge":
			f := file("x")
			f.Size = 1 << 62
			return []space.File{f, f}, false
		}
		if strings.HasPrefix(at, "skills/deep") {
			return []space.File{dir("deeper")}, false // for ever
		}
		return nil, false
	}
	d.sync()
	d.want("good:1 a\nb!name cut!many deep!unreadable huge!big liar!big twice!unreadable up!unreadable")
	if got := d.on.since(); slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "..") }) {
		t.Errorf("it went out of the directory: %v", got)
	}

	// Of a listing without an end nothing is taken for deleted.
	d.on.list = func(at string) ([]space.File, bool) {
		if at != "skills" {
			return nil, false
		}
		var out []space.File
		for i := range 5000 {
			out = append(out, dir(fmt.Sprintf("x/s-%d", i)))
		}
		return out, true
	}
	d.sync()
	all, err := d.All(t.Context(), d.agent)
	if err != nil || len(all.Skills) != 1 || all.Skills[0].Deleted || len(all.Refused) > 100 {
		t.Errorf("there are %d, %d not taken: %+v %v", len(all.Skills), len(all.Refused), all.Skills, err)
	}
}

// A file grows, or goes, while it is read: the look after that has it as it is then.
func TestAFileChangesWhileItIsRead(t *testing.T) {
	d := newDesk(t)
	d.on.skill("log", "x")
	d.on.put("log/a", "a")
	d.on.skill("other", "x")
	d.on.put("other/a", "a")
	once := true
	d.on.before = func(what, at string) error {
		if what == "open" && at == "skills/log/a" && once {
			once = false
			d.on.files[at] = entry{data: "a longer", mode: 0o644, at: 1000}
			delete(d.on.files, "skills/other/a")
		}
		return nil
	}
	d.sync()
	d.want("log:1")
	d.sync()
	d.want("log:1 other:1")
	if c, err := d.Content(t.Context(), d.agent, "log", 1); err != nil || c.Files[1].Path != "a" || c.Files[1].Size != 8 {
		t.Errorf("it is %+v %v", c, err)
	}
}

func TestThereCanBeSoMany(t *testing.T) {
	d := newDesk(t)
	for i := range skills.MaxSkills {
		d.on.skill(fmt.Sprintf("s-%d", i), "x")
	}
	d.sync()
	d.on.skill("a-first", "x") // by name before all of them
	d.sync()
	if got := d.says(); !strings.HasSuffix(got, " a-first!full") || strings.Contains(got, "x!") || d.count("SELECT count(*) FROM skills WHERE NOT deleted") != skills.MaxSkills {
		t.Errorf("there is %s", got)
	}
	d.on.remove("skills/s-7/")
	d.sync()
	if got := d.says(); strings.Contains(got, "full") || !strings.HasPrefix(got, "a-first:1 ") || !strings.Contains(got, "s-7:2x") {
		t.Errorf("there is %s", got)
	}
}

// Another machine is given what is kept, but for what is there already.
func TestAnotherMachine(t *testing.T) {
	d := newDesk(t)
	for _, name := range []string{"one", "two", "three", "gone", "same"} {
		d.on.skill(name, "The "+name+".")
	}
	d.on.put("one/bin/run", "run")
	d.on.files["skills/one/bin/run"] = entry{data: "run", mode: 0o755, at: 5}
	d.sync()
	d.on.remove("skills/gone")
	d.sync()
	d.want("gone:2x one:1 same:1 three:1 two:1")

	d.on = newFake()
	d.on.skill("two", "Of this machine.")
	d.on.skill("same", "The same.")
	d.on.put("three", "a file of that name")
	d.on.before = func(what, at string) error {
		if what == "write" && strings.HasPrefix(at, "skills/three/") {
			return &space.InvalidError{Reason: "not a directory"}
		}
		return nil
	}
	d.sync()
	d.want("gone:2x one:1 same:1 three:1 two:2 three!not_put_back")
	if got := d.on.files["skills/one/bin/run"]; got.data != "run" || got.mode != 0o755 {
		t.Errorf("it was put back as %+v", got)
	}
	if _, there := d.on.files["skills/gone/SKILL.md"]; there {
		t.Error("what was deleted came back")
	}
	now, err := skills.Current(t.Context(), d.pool, d.agent)
	if err != nil || !slices.Equal(now.PutBack, []string{"one"}) || !slices.Equal(now.Blocked, []string{"two"}) || now.Machine == "" {
		t.Errorf("it stands %+v %v", now, err)
	}
	// Nothing is read again that was just written, and later the way is free.
	d.on.since()
	d.on.before = nil
	d.on.remove("skills/three")
	d.sync()
	d.want("gone:2x one:1 same:1 three:1 two:2")
	if got := d.on.since(); slices.Contains(got, "open skills/one/SKILL.md") {
		t.Error("it reads what it wrote itself")
	}
	if _, there := d.on.files["skills/three/SKILL.md"]; !there {
		t.Error("it is not back though it could be")
	}
	if n := d.count("SELECT count(*) FROM skills WHERE name IN ('one', 'three', 'same')"); n != 3 {
		t.Errorf("putting them back made versions: %d", n)
	}
}

// What is put back may break off after any call to the machine. Nothing is taken for
// deleted then, nor what is there in part for the agent's own.
func TestPuttingBackBreaksOff(t *testing.T) {
	d := newDesk(t)
	for _, name := range []string{"one", "two"} {
		d.on.skill(name, "The "+name+".")
		d.on.put(name+"/a", "a")
		d.on.put(name+"/z", "z")
	}
	d.sync()
	broken := 0
	for n := 1; ; n++ {
		d.on = newFake()
		calls := 0
		d.on.before = func(string, string) error {
			if calls++; calls == n {
				return space.ErrNotConnected
			}
			return nil
		}
		err := d.Sync(t.Context(), d.agent, uuid.New())
		if err != nil && !skills.Away(err) {
			t.Fatal(err)
		}
		d.core()
		if err != nil {
			broken++
			if got := d.says(); got != "one:1 two:1" {
				t.Fatalf("after call %d there is %q", n, got)
			}
			d.sync()
		}
		d.want("one:1 two:1")
		now, e := skills.Current(t.Context(), d.pool, d.agent)
		if e != nil || !slices.Equal(now.PutBack, []string{"one", "two"}) || len(now.Blocked) > 0 {
			t.Fatalf("after call %d it stands %+v %v", n, now, e)
		}
		if len(d.on.files) != 7 {
			t.Fatalf("after call %d there are %v", n, slices.Sorted(maps.Keys(d.on.files)))
		}
		if err == nil {
			break
		}
	}
	if broken < 8 {
		t.Errorf("it broke off only %d times", broken)
	}
}

// Between storing files and writing down the version a core may be killed, too.
func TestAVersionIsWrittenWholeOrNotAtAll(t *testing.T) {
	d := newDesk(t)
	d.on.skill("one", "x")
	d.on.put("one/a", "a")
	exec := func(sql string) {
		t.Helper()
		if _, err := d.pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE FUNCTION broken() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'killed'; END $$`)
	exec(`CREATE TRIGGER broken BEFORE INSERT ON skill_files FOR EACH STATEMENT EXECUTE FUNCTION broken()`)
	if err := d.Sync(t.Context(), d.agent, uuid.New()); err == nil {
		t.Fatal("it went through")
	}
	all, err := d.All(t.Context(), d.agent)
	if err != nil || all.Problem != skills.ProblemFailed || !all.Done.IsZero() || len(all.Skills) > 0 {
		t.Errorf("the user sees %+v %v", all, err)
	}
	exec(`DROP TRIGGER broken ON skill_files`)
	d.core()
	d.sync()
	d.want("one:1")
	d.clock.Advance(1000 * time.Hour)
	if err := d.Files.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := d.count("SELECT count(*) FROM files"); n != 2 {
		t.Errorf("there are %d files", n)
	}
}

// An agent is awake in several conversations at once, and with others beside it.
func TestTwoLookAtOnce(t *testing.T) {
	d := newDesk(t)
	d.on.skill("one", "x")
	d.on.put("one/a", "a")
	other := (&spacetest.Fixture{T: t, Pool: d.pool}).NewAgent()
	var all sync.WaitGroup
	for i := range 8 {
		all.Go(func() {
			agent := d.agent
			if i%2 == 1 {
				agent = other
			}
			if err := d.Sync(t.Context(), agent, uuid.New()); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if n := d.count("SELECT count(*) FROM skills WHERE agent_id = $1", d.agent); n != 1 {
		t.Errorf("there are %d versions", n)
	}
}

// Why a look came to nothing is told to the user, and that one went through again.
func TestALookComesToNothing(t *testing.T) {
	d := newDesk(t)
	d.on.skill("one", "x")
	d.sync()
	before, err := d.All(t.Context(), d.agent)
	if err != nil || before.Problem != "" || !before.Done.Equal(before.Tried) || before.Done.IsZero() {
		t.Fatalf("it is %+v %v", before, err)
	}
	for want, fails := range map[string]error{
		skills.ProblemAway:    fmt.Errorf("the machine: %w", space.ErrNotConnected),
		skills.ProblemMachine: &space.InvalidError{Reason: "disk full of one"},
		skills.ProblemFailed:  errors.New("something else"),
	} {
		d.on.before = func(string, string) error { return fails }
		d.clock.Advance(time.Minute)
		if err := d.Sync(t.Context(), d.agent, uuid.New()); !errors.Is(err, fails) || skills.Away(err) != (want == skills.ProblemAway) {
			t.Errorf("%s: %v", want, err)
		}
		all, err := d.All(t.Context(), d.agent)
		if err != nil || all.Problem != want || !all.Done.Equal(before.Done) || !all.Tried.After(all.Done) || len(all.Skills) != 1 || all.Skills[0].Deleted {
			t.Errorf("%s: the user sees %+v %v", want, all, err)
		}
	}
	d.on.before = nil
	d.on.skill("two", "x")
	kept := d.Files
	broken, err := files.New(files.Options{Pool: d.pool, Clock: d.clock, Log: slog.New(slog.DiscardHandler), URL: "http://a:" + "b@127.0.0.1:1/none", Max: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	d.Files = broken
	if err := d.Sync(t.Context(), d.agent, uuid.New()); !errors.Is(err, files.ErrStorage) {
		t.Errorf("without the storage: %v", err)
	}
	if all, err := d.All(t.Context(), d.agent); err != nil || all.Problem != skills.ProblemStorage {
		t.Errorf("without the storage the user sees %+v %v", all, err)
	}
	d.Files = kept
	d.sync()
	d.want("one:1 two:1")
	// Whoever stops it is no fault of the machine's.
	ended, end := context.WithCancel(t.Context())
	d.on.before = func(string, string) error { end(); return ended.Err() }
	if err := d.Sync(ended, d.agent, uuid.New()); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
	if all, err := d.All(t.Context(), d.agent); err != nil || all.Problem != "" {
		t.Errorf("stopped, the user sees %+v %v", all, err)
	}
	if strings.Contains(d.log.String(), "disk full of one") {
		t.Errorf("the log says what the machine said: %s", d.log)
	}
}

// What an agent is told of, it is told of once.
func TestNewsIsToldOnce(t *testing.T) {
	t.Parallel()
	a, b, c := skills.Skill{Name: "a", Description: "A."}, skills.Skill{Name: "b", Description: "B."}, skills.Skill{Name: "c", Description: "C."}
	refused := []skills.Refused{{Name: "x", Why: skills.WhyBig, Since: time.Unix(9, 0)}}
	known := skills.Standing{Skills: []skills.Skill{a, b}, Machine: "1"}.Fresh()
	now := skills.Standing{Skills: []skills.Skill{{Name: "a", Description: "Other."}, c}, Refused: refused, Machine: "2", PutBack: []string{"a"}, Blocked: []string{"c"}}
	news, known := known.News(now)
	if !news.Listed() || !news.Troubled() || len(news.New) != 1 || len(news.Changed) != 1 || !slices.Equal(news.Gone, []string{"b"}) || len(news.Refused) != 1 || len(news.PutBack) != 1 || len(news.Blocked) != 1 {
		t.Errorf("it is told %+v", news)
	}
	refused[0].Since = time.Unix(10, 0)
	if news, _ := known.News(now); news.Listed() || news.Troubled() {
		t.Errorf("it is told again: %+v", news)
	}
	// In a context after that, the list is before it anew, and what is not taken is told.
	if news, _ := now.Fresh().News(now); news.Listed() || len(news.Refused) != 1 || len(news.PutBack)+len(news.Blocked) > 0 {
		t.Errorf("a new conversation is told %+v", news)
	}
	now.Refused[0].Why = skills.WhyMany
	if news, _ := known.News(now); len(news.Refused) != 1 {
		t.Error("it is not told that something else is wrong now")
	}
	now.Refused = nil
	_, known = known.News(now)
	now.Refused = refused
	if news, _ := known.News(now); len(news.Refused) != 1 {
		t.Error("it is not told when it comes again")
	}
}

// killer ends a core right after one of the things it writes down by itself.
type killer struct {
	left int
	kill context.CancelFunc
}

type tracedKey struct{}

func (k *killer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedKey{}, d.SQL)
}

func (k *killer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	sql, _ := ctx.Value(tracedKey{}).(string)
	alone := []string{"InsertFile", "FinishFile", "SetSkillMachine", "TouchSkillFiles", "SkillsDone"}
	if strings.EqualFold(sql, "commit") || slices.ContainsFunc(alone, func(n string) bool { return strings.Contains(sql, "name: "+n) }) {
		if k.left--; k.left == 0 {
			k.kill()
		}
	}
}

// A core may be killed after anything it writes down. The next one goes on, and in the
// end each change is there once: on a machine with some of its own, that is given two.
func TestACoreIsKilledAtAnyMoment(t *testing.T) {
	d := newDesk(t)
	survived := false
	for n := 1; !survived; n++ {
		if n > 60 {
			t.Fatal("it is killed again and again")
		}
		d.agent = (&spacetest.Fixture{T: t, Pool: d.pool}).NewAgent()
		d.on = newFake()
		d.on.skill("one", "x")
		d.on.put("one/a", "a")
		d.on.skill("two", "x")
		d.sync()
		d.on = newFake()
		d.on.skill("mine", "x")
		d.on.put("mine/a", "b")

		ctx, cancel := context.WithCancel(t.Context())
		cfg := d.pool.Config()
		cfg.ConnConfig.Tracer = &killer{n, cancel}
		pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		kept, err := files.New(files.Options{Pool: pool, Clock: d.clock, Log: slog.New(slog.DiscardHandler), URL: d.bucket.URL, Max: d.Files.Max})
		if err != nil {
			t.Fatal(err)
		}
		core := skills.New(skills.Options{Pool: pool, Clock: d.clock, Log: slog.New(slog.DiscardHandler), Files: kept, Machine: func(uuid.UUID) skills.Machine { return d.on }})
		survived = core.Sync(ctx, d.agent, uuid.New()) == nil && ctx.Err() == nil
		cancel()
		pool.Close()

		d.core()
		d.sync()
		d.want("mine:1 one:1 two:1")
		now, err := skills.Current(t.Context(), d.pool, d.agent)
		if err != nil || !slices.Equal(now.PutBack, []string{"one", "two"}) || len(now.Blocked) > 0 {
			t.Fatalf("killed at %d it stands %+v %v", n, now, err)
		}
		if len(d.on.files) != 6 {
			t.Fatalf("killed at %d there are %v", n, slices.Sorted(maps.Keys(d.on.files)))
		}
		if n := d.count("SELECT count(*) FROM skills WHERE agent_id = $1", d.agent); n != 3 {
			t.Fatalf("there are %d versions", n)
		}
	}
}
