package codingagent

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/codingagent/driver"
	"github.com/letterati/letterati/internal/db"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/prompt"
	"github.com/letterati/letterati/internal/rooms"
)

// maxKey is how much of a step's name is kept. It is in an index, which takes
// no long ones.
const maxKey = 500

// maxDetail is how much an agent is told of what the machine said to a turn that
// failed, in bytes, maxFile how much of the path of a file it changed, in
// characters, and maxFiles how many of these.
const (
	maxDetail = 1_000
	maxFile   = 200
	maxFiles  = 20
)

// finished is the end of a process, with why the next will not do better if it
// ended without having done anything.
type finished struct {
	problem driver.Problem
	missing bool
	// chance says that its end tells nothing of the program.
	chance bool
	// taken says that it was ended for somebody else, who takes the Space.
	taken bool
}

// applying writes one change down.
type applying struct {
	*worker
	q  *dbq.Queries
	tx pgx.Tx
	// session and grants are the columns of these names.
	session string
	grants  []json.RawMessage
	// byUser says that whatever ends now does because of the user.
	byUser bool
}

// save writes down what came of a change and all that the worker knows. Whoever
// calls it holds the row. process is empty when none runs any more.
func (w *worker) save(ctx context.Context, tx pgx.Tx, ch change, process string, f *finished) error {
	c := w.row.CodingAgent
	a := &applying{
		worker: w, q: dbq.New(tx), tx: tx, session: c.SessionID,
		byUser: c.StoppingAt != nil || w.row.Archived || w.row.Shut != "",
	}
	if f != nil && f.taken {
		a.byUser = true
	}
	if err := json.Unmarshal(c.Grants, &a.grants); err != nil {
		return fmt.Errorf("read the grants: %w", err)
	}
	for _, h := range ch.what {
		if err := a.happened(ctx, h); err != nil {
			return err
		}
	}
	if f != nil {
		if err := a.finish(ctx, *f); err != nil {
			return err
		}
	} else {
		session, err := json.Marshal(w.session)
		if err != nil {
			return fmt.Errorf("write down a session: %w", err)
		}
		w.mem.Session = session
	}
	if f != nil || c.StoppingAt != nil {
		// What it asked in the moment it was stopped too.
		if err := a.q.WithdrawRequests(ctx, dbq.WithdrawRequestsParams{CodingAgentID: w.id, Now: w.Clock.Now()}); err != nil {
			return err
		}
	}
	ended := false
	if c.StoppingAt != nil && w.compacts() && w.mem.Compaction == uuid.Nil && w.row.CompactionStopping {
		// The session was not told of it, and will not be.
		if err := w.compacted(ctx, a.q, driver.Compacted{State: driver.Stopped}); err != nil {
			return err
		}
		ended = true
	}
	quiet, tasks := f != nil || w.quiet(), []task(nil)
	if f == nil {
		tasks = w.tasks()
	}
	length := w.length()
	if a.session == "" {
		length = driver.Context{} // nothing of the one before goes on
	}
	done := slices.ContainsFunc(ch.what, func(h happened) bool {
		k, ok := h.Happening.(driver.Compacted)
		return ok && k.State == driver.Done
	})
	if length.Tokens > 0 && (done || length.Tokens != w.row.CodingAgent.ContextTokens) {
		if err := a.q.MeasureCompaction(ctx, dbq.MeasureCompactionParams{CodingAgentID: w.id, Tokens: length.Tokens}); err != nil {
			return fmt.Errorf("write down what a compaction left: %w", err)
		}
	}
	news := f != nil || !slices.Equal(tasks, w.listed) || length != contextOf(w.row.CodingAgent)
	if f != nil || !slices.Equal(tasks, w.listed) {
		if err := a.goOn(ctx, tasks); err != nil {
			return err
		}
	}
	w.news = quiet || news || ended || len(ch.what) > 0
	w.row.CodingAgent.ContextTokens, w.row.CodingAgent.ContextWindow, w.row.CodingAgent.ContextLimit = length.Tokens, length.Window, length.Limit
	// The next change may come before the row is read again.
	w.row.CodingAgent.SessionID, w.row.CodingAgent.Grants = a.session, db.CleanJSON(encode(a.grants), "\uFFFD")
	if quiet {
		w.row.CodingAgent.StoppingAt = nil
	}
	return a.q.SaveCodingAgent(ctx, dbq.SaveCodingAgentParams{
		ID: w.id, SessionID: a.session, ProcessID: process, ReadOffset: w.offset,
		State: db.CleanJSON(encode(w.mem), "\uFFFD"), Grants: w.row.CodingAgent.Grants,
		Stopped: quiet, Shown: w.news,
		ContextTokens: length.Tokens, ContextWindow: length.Window, ContextLimit: length.Limit,
	})
}

// goOn writes down what goes on beside the turns.
func (a *applying) goOn(ctx context.Context, tasks []task) error {
	p := dbq.PutCodingTasksParams{CodingAgentID: a.id, Turns: []uuid.UUID{}, Keys: []string{}, CanEnd: []bool{}}
	for _, t := range tasks {
		p.Turns, p.Keys, p.CanEnd = append(p.Turns, t.turn), append(p.Keys, t.key), append(p.CanEnd, t.CanEnd)
	}
	if err := a.q.PutCodingTasks(ctx, p); err != nil {
		return fmt.Errorf("write down what goes on: %w", err)
	}
	a.listed = tasks
	return nil
}

// uid is the UUID a driver's name for something stands for.
func (w *worker) uid(name string) uuid.UUID {
	if id, err := uuid.Parse(name); err == nil {
		return id
	}
	return uuid.NewSHA1(w.id, []byte(name))
}

func (a *applying) happened(ctx context.Context, one happened) error {
	switch h := one.Happening.(type) {
	case driver.Opened:
		a.session, _ = clip(h.Session, maxKey)
	case driver.Lost:
		// One that has taken nothing has nothing to forget.
		a.session, a.mem.Lost, a.mem.Useless = "", a.mem.Lost || !a.mem.Blank, true
	case driver.Taken:
		return a.taken(ctx, h)
	case driver.TurnBegan:
		return a.began(ctx, h, one.settings)
	case driver.Did:
		turn := h.Turn
		if turn == "" {
			turn = a.mem.Turn
		}
		return a.did(ctx, turn, Step{Step: cleanStep(h.Step), Pictures: one.pictures, Unkept: one.unkept})
	case driver.Asked:
		return a.asked(ctx, h)
	case driver.Withdrawn:
		for id, name := range a.mem.Asked {
			if name == h.Request {
				delete(a.mem.Asked, id)
				_, err := a.q.DecideCodingRequest(ctx, dbq.DecideCodingRequestParams{ID: id, State: requestGone, StepState: string(driver.Stopped), Now: a.Clock.Now()})
				return err
			}
		}
	case driver.Resisted:
		return a.q.CodingTaskResisted(ctx, dbq.CodingTaskResistedParams{CodingAgentID: a.id, TurnID: a.uid(h.Turn), Key: stepKey(h.Key)})
	case driver.Compacting:
		now := a.Clock.Now()
		a.mem.Lively, a.mem.Failed, a.row.CompactionBegan = true, 0, &now
		if err := a.q.BeginCompaction(ctx, dbq.BeginCompactionParams{ID: a.row.Compaction, Now: now, Tokens: cmp.Or(h.Tokens, a.row.CodingAgent.ContextTokens)}); err != nil {
			return fmt.Errorf("begin a compaction: %w", err)
		}
	case driver.Compacted:
		ended := h.State == driver.Failed && h.Problem != nil && h.Problem.Kind == driver.ProblemEnded
		switch {
		case !a.mem.Late.IsZero() && h.State != driver.Done && !a.row.CompactionStopping:
			h = driver.Compacted{State: driver.Failed, Problem: &driver.Problem{Kind: ProblemLate}}
		case ended && a.byUser:
			h = driver.Compacted{State: driver.Stopped}
			if because := a.uncompacted(); because != nil {
				h = *because
			}
		}
		return a.compacted(ctx, a.q, h)
	case driver.Granted:
		a.grants = append(a.grants, h.Grant)
	case driver.TurnEnded:
		return a.ended(ctx, h)
	}
	return nil
}

// compacted writes down the end of the compaction there is. Whoever calls it holds the row.
func (w *worker) compacted(ctx context.Context, q *dbq.Queries, h driver.Compacted) error {
	var problem []byte
	if h.Problem != nil {
		problem = encodeProblem(*h.Problem)
	}
	if err := q.EndCompaction(ctx, dbq.EndCompactionParams{ID: w.row.Compaction, State: string(h.State), Problem: problem, Now: w.Clock.Now()}); err != nil {
		return fmt.Errorf("end a compaction: %w", err)
	}
	w.row.Compaction, w.row.CompactionStopping, w.row.CompactionBegan = uuid.Nil, false, nil
	w.mem.Compaction, w.mem.Late = uuid.Nil, time.Time{}
	return nil
}

func (a *applying) began(ctx context.Context, h driver.TurnBegan, s driver.Settings) error {
	if a.mem.Turn != "" && a.mem.Turn != h.Turn {
		// Only one can run, and it is this one.
		if err := a.ended(ctx, driver.TurnEnded{Turn: a.mem.Turn, State: driver.Done}); err != nil {
			return err
		}
	}
	a.mem.Turn, a.mem.Begun = h.Turn, h.Alone
	if !h.Alone {
		a.mem.For = nil
	}
	if err := a.q.EndWaitsForUser(ctx, dbq.EndWaitsForUserParams{ConversationID: a.row.ConversationID}); err != nil {
		return fmt.Errorf("the turn before is not the last any more: %w", err)
	}
	if err := a.q.BeginCodingTurn(ctx, dbq.BeginCodingTurnParams{
		ID: a.uid(h.Turn), CodingAgentID: a.id, Model: s.Model, Effort: s.Effort, Permission: permission(s.Free), Now: a.Clock.Now(),
	}); err != nil {
		return fmt.Errorf("begin a turn: %w", err)
	}
	if !a.mem.Lost {
		return nil
	}
	a.mem.Lost = false
	return a.did(ctx, h.Turn, Step{Step: driver.Step{
		Key: "lost", Kind: driver.Notice, State: driver.Done, Text: prompt.CodingLost(a.row.CodingAgent.Language),
	}})
}

func (a *applying) taken(ctx context.Context, h driver.Taken) error {
	a.mem.Given = slices.DeleteFunc(a.mem.Given, func(id string) bool { return id == h.Input })
	a.mem.Lively, a.mem.Failed, a.mem.Blank = true, 0, false
	inbox, err := a.q.CodingInbox(ctx, a.row.MemberID)
	if err != nil {
		return fmt.Errorf("read what it was told: %w", err)
	}
	taken := a.takenWith(inbox, h.Input, a.mem.Given)
	if len(taken) == 0 {
		return nil // it is known already
	}
	seen := make([]int64, len(taken))
	for i, m := range taken {
		seen[i] = m.Event.ID
	}
	if err := a.q.MarkSeen(ctx, dbq.MarkSeenParams{MemberID: a.row.MemberID, EventIds: seen}); err != nil {
		return fmt.Errorf("write down what it heard: %w", err)
	}
	said := taken[len(taken)-1].Event
	if by := said.AuthorID; by != nil && !slices.Contains(a.mem.For, *by) {
		a.mem.For = append(a.mem.For, *by)
	}
	if !a.mem.Begun {
		a.mem.Begun = true
		return nil
	}
	if said.Kind == events.KindNudge || said.Kind == events.KindSecretSettled {
		return nil // an agent may read what the turn did, and these are for one alone
	}
	event := said.ID
	return a.did(ctx, h.Turn, Step{Step: driver.Step{Key: "heard:" + strconv.FormatInt(event, 10), Kind: Heard, State: driver.Done}, Event: event})
}

// stepKey is a driver's name for a step as it is kept.
func stepKey(key string) string {
	key, _ = clip(key, maxKey)
	return key
}

func (a *applying) did(ctx context.Context, turn string, s Step) error {
	s.Key, s.Parent = stepKey(s.Key), stepKey(s.Parent)
	if err := a.q.PutCodingStep(ctx, dbq.PutCodingStepParams{
		TurnID: a.uid(turn), CodingAgentID: a.id, Key: s.Key, Parent: s.Parent, Kind: string(s.Kind), State: string(s.State),
		Body: encode(s), Brief: encode(brief(s)), Now: a.Clock.Now(),
	}); err != nil {
		return fmt.Errorf("write down a step: %w", err)
	}
	if len(s.Pictures) == 0 {
		return nil
	}
	// They are in no message, so that no agent finds them.
	ids := make([]uuid.UUID, len(s.Pictures))
	for i, f := range s.Pictures {
		ids[i] = f.ID
	}
	if _, err := a.q.KeepFiles(ctx, dbq.KeepFilesParams{Ids: ids}); err != nil {
		return fmt.Errorf("keep the pictures of a step: %w", err)
	}
	return nil
}

func (a *applying) asked(ctx context.Context, h driver.Asked) error {
	id, now := a.uid(h.Request.ID), a.Clock.Now()
	if a.mem.Asked == nil {
		a.mem.Asked = map[uuid.UUID]string{}
	}
	a.mem.Asked[id] = h.Request.ID
	if err := a.q.PutCodingRequest(ctx, dbq.PutCodingRequestParams{
		ID: id, CodingAgentID: a.id, TurnID: a.uid(h.Turn), Body: encode(cleanRequest(h.Request)), Now: now,
	}); err != nil {
		return fmt.Errorf("write down a request: %w", err)
	}
	what, cut := asked(a.row.CodingAgent.Directory, cleanRequest(h.Request)).Shown()
	if err := rooms.Asks(ctx, a.tx, a.row.ConversationID, id, events.Waits{
		By: rooms.CodingNames[a.row.CodingAgent.Vendor], Request: encode(what), Cut: cut,
	}, now); err != nil {
		return err
	}
	return a.did(ctx, h.Turn, Step{Step: driver.Step{Key: "asked:" + id.String(), Kind: Asked, State: driver.Running}, Request: id.String()})
}

func (a *applying) ended(ctx context.Context, h driver.TurnEnded) error {
	id := a.uid(h.Turn)
	if a.mem.Turn == h.Turn {
		a.mem.Turn, a.mem.Begun, a.mem.Owed = "", false, nil
	}
	stands, err := a.q.GetCodingAgent(ctx, a.id)
	if err != nil {
		return err
	}
	if stands.Shut == ProblemRemoved {
		// It ended when it was taken out, whatever it came to since. Nobody says
		// anything in a room they are not in.
		h.State, h.Problem, h.Say = driver.Stopped, nil, ""
	}
	if a.byUser && h.State == driver.Failed && h.Problem != nil && h.Problem.Kind == driver.ProblemEnded {
		h.State, h.Problem = driver.Stopped, nil
	}
	var problem []byte
	if h.Problem != nil {
		problem = encodeProblem(*h.Problem)
	}
	if h.Problem != nil && h.Problem.Kind == driver.ProblemNotFree {
		// In an agent's own Space nobody else could change that.
		if err := a.q.AskInstead(ctx, a.id); err != nil {
			return fmt.Errorf("have a coding agent ask: %w", err)
		}
	}
	if h.Problem != nil && h.Problem.Kind == driver.ProblemLimit && a.row.CodingAgent.SpaceID != nil {
		a.doubt(program{*a.row.CodingAgent.SpaceID, a.row.CodingAgent.Vendor})
	}
	if h.Problem != nil && (h.Problem.Kind == driver.ProblemMissing || h.Problem.Kind == driver.ProblemSignedOut) && a.row.CodingAgent.SpaceID != nil {
		// It is not as it was found any more, and the page offers what has to be done now.
		a.looks.forget(*a.row.CodingAgent.SpaceID)
	}
	now := a.Clock.Now()
	n, err := a.q.EndCodingTurn(ctx, dbq.EndCodingTurnParams{
		ID: id, CodingAgentID: a.id, ConversationID: &a.row.ConversationID, State: string(h.State), Problem: problem, AskedBy: a.mem.For, Now: now,
	})
	if err != nil {
		return fmt.Errorf("end a turn: %w", err)
	}
	if n == 0 {
		return nil
	}
	if err := a.q.MarkHandled(ctx, a.row.MemberID); err != nil {
		return fmt.Errorf("write down what was dealt with: %w", err)
	}
	end := rooms.TurnEnd{Conversation: a.row.ConversationID, Member: a.row.MemberID, Request: rooms.TurnRequest + id.String(), Text: events.Clean(kept(h.Say)), For: a.mem.For, Now: now}
	if stands.CodingAgent.StoppingAt != nil {
		end.For = nil // the user stopped the room, though it may go on by now
	}
	if h.Problem == nil && h.State != driver.Done {
		h.Problem = away(stands)
	}
	if end.Turn, err = a.brief(ctx, id, h, now); err != nil {
		return err
	}
	return rooms.EndTurn(ctx, a.tx, end)
}

// brief is what an agent is told of a turn that has ended.
func (a *applying) brief(ctx context.Context, id uuid.UUID, h driver.TurnEnded, now time.Time) (events.Turn, error) {
	began, err := a.q.TurnBegan(ctx, id)
	if err != nil {
		return events.Turn{}, fmt.Errorf("since when a turn ran: %w", err)
	}
	return briefTurn(ctx, a.q, a.row.CodingAgent.Directory, id, h.State, h.Problem, now.Sub(began))
}

func briefTurn(ctx context.Context, q *dbq.Queries, directory string, id uuid.UUID, state driver.State, problem *driver.Problem, took time.Duration) (events.Turn, error) {
	out := events.Turn{ID: rooms.Short(id), State: string(state), TookMS: max(0, took.Milliseconds())}
	if problem != nil {
		out.Problem = problem.Kind
		out.Detail, _ = clip(problem.Detail, maxDetail)
	}
	n, err := q.CountCommands(ctx, id)
	if err != nil {
		return out, fmt.Errorf("count the commands of a turn: %w", err)
	}
	out.Commands, out.Failed = int(n.Commands), int(n.Failed)
	files, err := q.ChangedFiles(ctx, dbq.ChangedFilesParams{TurnID: id, Most: maxFiles})
	if err != nil {
		return out, fmt.Errorf("the files a turn changed: %w", err)
	}
	for _, f := range files {
		out.Files = append(out.Files, events.TurnFile{Path: within(directory, f.Path), Kind: f.Kind, Added: int(f.Added), Removed: int(f.Removed)})
		out.More = int(f.Total) - len(files)
	}
	return out, nil
}

// within is a path from a directory, if it is in that, and fit to stand in a
// line.
func within(directory, path string) string {
	return rooms.Plain(strings.TrimPrefix(path, strings.TrimSuffix(directory, "/")+"/"), maxFile)
}

func encodeProblem(p driver.Problem) []byte {
	p.Detail, _ = clip(p.Detail, 4000)
	return encode(p)
}

// finish closes whatever the process has left open. Its session has said all
// it knows of that.
func (a *applying) finish(ctx context.Context, f finished) error {
	running, err := a.q.RunningTurns(ctx, a.id)
	if err != nil {
		return err
	}
	for _, id := range running {
		if err := a.ended(ctx, driver.TurnEnded{Turn: id.String(), State: driver.Failed, Problem: &driver.Problem{Kind: driver.ProblemEnded, Detail: f.problem.Detail}}); err != nil {
			return err
		}
	}
	state := driver.Unanswered
	if a.byUser {
		state = driver.Stopped
	}
	if _, err := a.q.EndCodingSteps(ctx, dbq.EndCodingStepsParams{CodingAgentID: a.id, State: string(state), Now: a.Clock.Now()}); err != nil {
		return err
	}
	failed := a.mem.Failed
	if a.compacts() {
		// It waits for the next process, unless that cannot be.
		over := a.uncompacted()
		switch {
		case over != nil:
		case a.session == "":
			over = &driver.Compacted{State: driver.Failed, Problem: &driver.Problem{Kind: driver.ProblemNothing}}
		case a.row.CompactionBegan != nil:
			over = &driver.Compacted{State: driver.Failed, Problem: &driver.Problem{Kind: driver.ProblemEnded, Detail: f.problem.Detail}}
		}
		if over != nil {
			if err := a.compacted(ctx, a.q, *over); err != nil {
				return err
			}
		}
	}
	if in := a.mem.Given; (len(in) > 0 || a.mem.Compaction != uuid.Nil) && !a.mem.Lively && !a.byUser && !a.mem.Useless {
		// It has not even begun. That may be an accident.
		if !f.chance {
			failed++
		}
		if failed >= tries || f.missing {
			failed = 0
			if a.mem.Compaction != uuid.Nil {
				if err := a.compacted(ctx, a.q, driver.Compacted{State: driver.Failed, Problem: &f.problem}); err != nil {
					return err
				}
			}
			inbox, err := a.q.CodingInbox(ctx, a.row.MemberID)
			if err != nil {
				return err
			}
			var known int64
			for _, m := range inbox {
				if slices.Contains(in, a.inputID(m)) {
					known = m.Event.ID
				}
			}
			if len(in) > 0 {
				if err := a.unbegun(ctx, a.tx, f.problem, known, authors(inbox)); err != nil {
					return err
				}
			}
		}
	}
	untold := a.mem.Stops
	if a.worker.session != nil {
		untold = a.worker.session.Untold()
	}
	a.mem = memory{Failed: failed, Lost: a.mem.Lost, For: a.mem.For, Blank: a.mem.Blank, Stops: untold}
	a.offset = 0
	return nil
}

// The states of coding_requests that are no verdict.
const (
	requestWaiting = "waiting"
	requestGone    = "gone"
)
