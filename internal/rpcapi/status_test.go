package rpcapi_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/rpcapi"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/timeline"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// What is wrong is told, with all that is not, and to look at it asks nobody anything.
func TestAPageHasTheStatus(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, url := t.Context(), c.URL+rpcapi.Prefix
	api, lists := letterativ1connect.NewStatusServiceClient(h, url), letterativ1connect.NewModelServiceClient(h, url)
	names := map[string]string{"": ""}
	get := func() *letterativ1.GetStatusResponse {
		t.Helper()
		res, err := api.GetStatus(ctx, connect.NewRequest(&letterativ1.GetStatusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	// All that is to be done, and how much is in order.
	todo := func() (open []string, ok int) {
		t.Helper()
		for _, one := range get().GetChecks() {
			if one.GetOk() {
				ok++
				continue
			}
			if ok > 0 {
				t.Error("what is to be done comes after what is not")
			}
			what := names[one.GetAgentId()] + " "
			switch of := one.GetAbout().(type) {
			case *letterativ1.Check_Use:
				what += of.Use.GetUsage() + " " + of.Use.GetModel().GetProvider()
			case *letterativ1.Check_Outage:
				what += of.Outage.GetProblem().GetProvider() + " " + of.Outage.GetProblem().GetKind().String()
			case *letterativ1.Check_Platform:
				what += of.Platform.GetName() + " " + of.Platform.GetAccount().GetProblem().String()
			case *letterativ1.Check_Space:
				what += of.Space.GetPlace().GetName() + " " + of.Space.GetState().String() + " " + of.Space.GetProblem().GetKind().String()
			case *letterativ1.Check_Skills:
				what += of.Skills.GetProblem().String() + " " + strings.Repeat("x", int(of.Skills.GetRefused()))
			}
			open = append(open, strings.TrimSpace(what))
		}
		slices.Sort(open)
		return open, ok
	}
	expect := func(when string, ok int, want ...string) {
		t.Helper()
		slices.Sort(want)
		if open, n := todo(); n != ok || !slices.Equal(open, want) {
			t.Errorf("%s: %d in order, and to be done\n%s\nwant %d and\n%s", when, n, strings.Join(open, "\n"), ok, strings.Join(want, "\n"))
		}
	}
	// Without the other uses one can do.
	expect("nothing is set up", 5, "chat")

	var asked atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		_, _ = io.WriteString(w, `{"data":[{"id":"m-1","context_length":200000,"max_input_tokens":200000},{"id":"m-2","context_length":200000,"max_input_tokens":200000}]}`)
	}))
	t.Cleanup(provider.Close)
	for _, id := range []string{llm.ProviderOpenAI, llm.ProviderAnthropic} {
		if _, err := lists.Connect(ctx, connect.NewRequest(&letterativ1.ConnectRequest{Provider: id, Key: "good", BaseUrl: provider.URL})); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := c.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	ids := map[string]uuid.UUID{}
	for _, name := range []string{"Ada", "Bea", "Gone"} {
		id := uuid.New()
		ids[name], names[id.String()] = id, name
		if _, err := letterativ1connect.NewAgentServiceClient(h, url).
			WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id.String(), Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO im_accounts (id, agent_id, platform, account, name, handle, credential, peer_id, paired_at, connected_at)
			VALUES (gen_random_uuid(), $1, 'telegram', $2, $2, $2, '', '7', now(), now())`, id, name)
	}
	exec("UPDATE agents SET awake_at = now()")
	exec("UPDATE agents SET dormant_since = now() WHERE person_id IN ($1, $2)", ids["Bea"], ids["Gone"])
	exec("UPDATE agents SET goodbye_at = now() WHERE person_id = $1", ids["Gone"])

	// The machine refuses the first try and leaves the second without an answer.
	machine, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tries := make(chan net.Conn)
	t.Cleanup(func() { _ = machine.Close() })
	go func() {
		defer close(tries)
		for {
			conn, err := machine.Accept()
			if err != nil {
				return
			}
			tries <- conn
		}
	}()
	places := letterativ1connect.NewSpaceServiceClient(h, url)
	at := machine.Addr().(*net.TCPAddr)
	made := map[string]string{}
	for _, name := range []string{"Desk", "Attic"} {
		res, err := places.CreateSpace(ctx, connect.NewRequest(&letterativ1.CreateSpaceRequest{Place: &letterativ1.SpacePlace{Name: name, Host: "127.0.0.1", Port: int32(at.Port), User: "wren"}})) //nolint:gosec // a port
		if err != nil {
			t.Fatal(err)
		}
		made[name] = res.Msg.GetSpaceId()
	}
	if _, err := places.SetSpaceEnabled(ctx, connect.NewRequest(&letterativ1.SetSpaceEnabledRequest{SpaceId: made["Attic"]})); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO space_grants (space_id, agent_id, mode, note, main, created_at) VALUES ($1, $2, 'exclusive', '', true, now())", made["Desk"], ids["Ada"])
	exec("INSERT INTO skills (agent_id, name, version, description, created_at) VALUES ($1, 'bake-bread', 1, 'How to bake.', now())", ids["Ada"])
	exec(`INSERT INTO skill_syncs (agent_id, refused, problem, tried_at) VALUES ($1, '[{"name":"kept","why":"not_put_back"}]', 'away', now())`, ids["Ada"])
	asked.Store(0)
	// Six uses, two bots, two Spaces and one agent's Skills.
	expect("all is in order", 11)
	if n := asked.Load(); n != 0 {
		t.Errorf("a provider was asked %d times", n)
	}

	running, stop := context.WithCancel(ctx)
	over := make(chan struct{})
	go func() { defer close(over); c.spaces.Run(running) }()
	defer func() { stop(); <-over }()
	_ = (<-tries).Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if open, _ := todo(); len(open) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the machine that is not there is in order")
		}
	}
	const desk = "Desk SPACE_STATE_FAILED KIND_HANDSHAKE"
	expect("a machine does not answer", 10, desk)
	c.clock.Advance(time.Minute)
	defer (<-tries).Close() //nolint:errcheck // it is no better off while it is tried again

	list := func(agent *string, usage string, of ...string) {
		t.Helper()
		to := &letterativ1.ModelList{}
		for _, one := range of {
			provider, model, _ := strings.Cut(one, "/")
			to.Models = append(to.Models, &letterativ1.ChosenModel{Provider: provider, Model: model})
		}
		if _, err := lists.SetModels(ctx, connect.NewRequest(&letterativ1.SetModelsRequest{AgentId: agent, Usage: usage, List: to})); err != nil {
			t.Fatal(err)
		}
	}
	ada := ids["Ada"].String()
	list(nil, "chat", "anthropic/m-1", "openai/m-2")
	list(nil, "hearing")
	list(&ada, "outside", "openai/m-1")
	refused := &llm.Error{Kind: llm.KindAuth, Provider: llm.ProviderAnthropic}
	c.models.Outages.Failed(llm.Target{Provider: llm.ProviderAnthropic, Model: "m-1"}, refused)
	c.models.Outages.Failed(llm.Target{Provider: llm.ProviderGemini, Model: "m-1"}, &llm.Error{Kind: llm.KindLimit, Provider: llm.ProviderGemini}) // nobody has it
	c.models.Outages.Failed(llm.Target{Provider: llm.ProviderOpenAI, Model: "m-2"}, &llm.Error{Kind: llm.KindUnavailable, Provider: llm.ProviderOpenAI})
	exec("INSERT INTO agent_voices (agent_id, place, provider, voice, name) VALUES ($1, 1, 'vocu', 'v-1', 'Warm')", ids["Ada"])
	c.models.Outages.Failed(llm.Target{Provider: llm.ProviderVocu, Model: "v-1"}, &llm.Error{Kind: llm.KindAuth, Provider: llm.ProviderVocu})
	exec("UPDATE im_accounts SET problem = 'refused' WHERE agent_id <> $1", ids["Ada"])
	exec("UPDATE im_accounts SET peer_id = NULL, paired_at = NULL WHERE agent_id = $1", ids["Ada"])
	exec(`UPDATE skill_syncs SET refused = '[{"name":"kept","why":"not_put_back"},{"name":"a","why":"name"},{"name":"b","why":"big"}]', problem = 'machine'`)
	asked.Store(0) // a model that is chosen has its provider's list read
	broken := []string{
		desk, "anthropic KIND_AUTH", "Ada vocu KIND_AUTH", "Ada Telegram IM_PROBLEM_UNSPECIFIED", "Bea Telegram IM_PROBLEM_REFUSED", "Ada PROBLEM_MACHINE xx",
	}
	// Claude cannot search the web, nobody chose one that does, and that is in order.
	expect("something is wrong everywhere", 7, broken...)
	if _, err := lists.Disconnect(ctx, connect.NewRequest(&letterativ1.DisconnectRequest{Provider: llm.ProviderOpenAI})); err != nil {
		t.Fatal(err)
	}
	expect("an agent's own list is of no use", 7, append(broken, "Ada outside openai")...)

	// Which model each agent talks with.
	member := func(agent uuid.UUID, conversation string) (id uuid.UUID) {
		t.Helper()
		if err := c.pool.QueryRow(ctx, "SELECT id FROM members WHERE person_id = $1 AND conversation_id = "+conversation, agent).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	group := uuid.New()
	exec("INSERT INTO conversations (id, topic, created_at) VALUES ($1, 'Birds', now())", group)
	exec("INSERT INTO group_chats (conversation_id, platform, platform_name, chat_id) VALUES ($1, 'telegram', 'Telegram', '-7')", group)
	exec("INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES (gen_random_uuid(), $1, $2, now())", group, ids["Ada"])
	thinks := func(member uuid.UUID, steps ...timeline.Step) (seqs []int64) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
			w, err := timeline.Write(ctx, tx, ids["Ada"], member, c.clock.Now())
			if err != nil {
				return err
			}
			in, err := w.Begin(ctx, "", "", "", "", "", skills.Standing{}, nil, nil)
			for _, s := range steps {
				seq, e := w.Record(ctx, in.ID, timeline.KindStep, 0, s)
				if e != nil {
					return e
				}
				seqs = append(seqs, seq)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return seqs
	}
	itself := timeline.Step{Provider: "anthropic", Model: "m-1"}
	other := timeline.Step{Provider: "openai", Model: "m-2", For: &timeline.Absent{Provider: "anthropic", Model: "m-1", Kind: llm.KindAuth}}
	own := member(ids["Ada"], "(SELECT main_conversation_id FROM agents WHERE person_id = $1)")
	seqs := thinks(own, other, itself, other)
	thinks(own, other, other)
	thinks(own) // a new one, in which it has not said anything yet
	thinks(member(ids["Ada"], "'"+group.String()+"'"), timeline.Step{Provider: "openai", Model: "m-1"})
	used := map[string]*letterativ1.ModelInUse{}
	for _, u := range get().GetModels() {
		used[names[u.GetAgentId()]] = u
	}
	if len(used) != 2 {
		t.Fatalf("the models of %v", used)
	}
	if u := used["Ada"]; u.GetModel().GetModel() != "m-2" || u.GetPlace() != 2 || u.GetInsteadOf().GetWhy() != letterativ1.ModelProblem_KIND_AUTH || u.GetSinceStep() != seqs[2] {
		t.Errorf("another one answers since step %d: %v", seqs[2], u)
	}
	if u := used["Bea"]; u.GetModel() != nil {
		t.Errorf("one that never talked did so with %v", u)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("a provider was asked %d times", n)
	}
}
