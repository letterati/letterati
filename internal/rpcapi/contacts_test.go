package rpcapi_test

import (
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

func TestAPageHasContacts(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, base := t.Context(), c.URL+rpcapi.Prefix
	api, talk, people := letterativ1connect.NewContactServiceClient(h, base), letterativ1connect.NewConversationServiceClient(h, base), letterativ1connect.NewAgentServiceClient(h, base)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ferney := uuid.NewString()
	_, err := people.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: ferney, Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en"}))
	must(err)
	_, err = c.pool.Exec(ctx, "UPDATE agents SET awake_at = now()")
	must(err)
	writes := func(key, name, text string, named ...events.NamedFile) {
		t.Helper()
		must(pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
			return rooms.Hear(ctx, tx, rooms.Heard{
				Agent: uuid.MustParse(ferney), Via: events.Via{Platform: "telegram", Name: "Telegram"}, Key: key, Peer: key, Name: name, Handle: key + "_t",
				Text: text, Named: named, Request: "im:" + uuid.NewString(), At: c.clock.Now(),
			}, c.clock.Now())
		}))
	}
	list := func() *letterativ1.ListContactsResponse {
		t.Helper()
		res, err := api.ListContacts(ctx, connect.NewRequest(&letterativ1.ListContactsRequest{AgentId: ferney}))
		must(err)
		return res.Msg
	}
	if all := list(); all.GetRules().GetOpen() || all.GetRules().GetWakes() != 48 || len(all.GetContacts()) != 0 {
		t.Errorf("at first %v", all)
	}
	writes("mira", "Mira", "May I?")
	writes("omar", "Omar", "", events.NamedFile{Name: "plan.pdf"})
	all := list()
	if all.GetAllowed() != 0 || all.GetRefused() != 2 || len(all.GetContacts()) != 2 {
		t.Fatalf("two wrote: %v", all)
	}
	omar, mira := all.GetContacts()[0], all.GetContacts()[1]
	if mira.GetName() != "Mira" || mira.GetHandle() != "mira_t" || mira.GetPlatform() != "Telegram" || mira.GetOpen() || mira.GetUnread() != 0 || mira.GetLastMessageAt() == nil ||
		mira.GetAgentId() != ferney || mira.GetAgent().GetAgentId() != ferney {
		t.Errorf("one of them is %v", mira)
	}

	decides := func(id string, access letterativ1.Access) {
		t.Helper()
		was := c.im.Revision()
		_, err := api.SetAccess(ctx, connect.NewRequest(&letterativ1.SetAccessRequest{Id: id, Access: access}))
		must(err)
		if c.im.Revision() == was {
			t.Error("nobody asks again what was not sent")
		}
	}
	decides(mira.GetId(), letterativ1.Access_ACCESS_ALLOWED)
	decides(omar.GetId(), letterativ1.Access_ACCESS_BLOCKED)
	writes("mira", "Mira", "Thank you.")
	one, err := api.GetContact(ctx, connect.NewRequest(&letterativ1.GetContactRequest{Id: mira.GetId()}))
	must(err)
	if is := one.Msg.GetContact(); !is.GetOpen() || is.GetAccess() != letterativ1.Access_ACCESS_ALLOWED || is.GetUnread() != 1 || is.GetNextAt() == nil {
		t.Errorf("then she is %v", is)
	}

	// What the user says there is a whisper, and what the external person says has their mark.
	_, err = talk.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{ConversationId: mira.GetId(), Id: uuid.NewString(), Text: "Be kind.", TimeZone: "UTC"}))
	must(err)
	said, err := talk.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: mira.GetId()}))
	must(err)
	if e := said.Msg.GetEvents(); len(e) != 3 || e[1].GetAgentId() != mira.GetPersonId() || e[1].GetMessage().GetWhisper() || e[1].GetMessage().GetVia() != "Telegram" ||
		e[2].GetAgentId() != "" || !e[2].GetMessage().GetWhisper() {
		t.Errorf("said was %v", e)
	}
	said, err = talk.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: omar.GetId()}))
	must(err)
	if e := said.Msg.GetEvents(); len(e) != 2 || e[0].GetMessage().GetNamed()[0].GetName() != "plan.pdf" || !e[1].GetBlocked() {
		t.Errorf("the other has %v", e)
	}

	rules := func(agent string, wakes int32) error {
		_, err := api.SetContactRules(ctx, connect.NewRequest(&letterativ1.SetContactRulesRequest{AgentId: agent, Rules: &letterativ1.ContactRules{Open: true, Wakes: wakes}}))
		return err
	}
	must(rules(ferney, 5))
	if r := list().GetRules(); !r.GetOpen() || r.GetWakes() != 5 {
		t.Errorf("the rules are %v", r)
	}
	for what, err := range map[string]error{"no number": rules(ferney, 0), "too many": rules(ferney, 501)} {
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, gone := api.GetContact(ctx, connect.NewRequest(&letterativ1.GetContactRequest{Id: uuid.NewString()}))
	_, none := api.SetAccess(ctx, connect.NewRequest(&letterativ1.SetAccessRequest{Id: ferney}))
	for what, err := range map[string]error{"no agent": rules(uuid.NewString(), 5), "no chat": gone, "nor one to decide on": none} {
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := api.SetAccess(ctx, connect.NewRequest(&letterativ1.SetAccessRequest{Id: mira.GetId(), Access: 9})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("an access there is none of: %v", err)
	}

	// The page of such a chat tells that it is open.
	system := letterativ1connect.NewSystemServiceClient(h, base)
	_, err = system.ReportPage(ctx, connect.NewRequest(&letterativ1.ReportPageRequest{PageId: uuid.NewString(), Number: 1, Visible: true, OpenId: mira.GetId()}))
	must(err)
	if !c.pages.At(uuid.MustParse(mira.GetId())) || c.pages.At(uuid.MustParse(omar.GetId())) {
		t.Error("it is not known which of them is open")
	}
}

func TestTheOwnerSeesWhatAnAgentKeepsAboutSomebody(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewMemoryServiceClient(h, c.URL+rpcapi.Prefix)
	ferney := uuid.New()
	if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
		WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: ferney.String(), Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en"})); err != nil {
		t.Fatal(err)
	}
	c.lived(t, ferney.String(), "Hello.") // before there is a second conversation, as it expects
	if err := pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
		return rooms.Hear(ctx, tx, rooms.Heard{Agent: ferney, Via: events.Via{Platform: "telegram", Name: "Telegram"}, Key: "mira", Peer: "mira", Name: "Mira", Text: "Hi.", Request: "im:1", At: c.clock.Now()}, c.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.pool.Exec(ctx, `INSERT INTO private_notes (agent_id, person_id, version, text, step, created_at)
		SELECT agent_id, person_id, v.version, v.text, 1, now() FROM private_chats, (VALUES (1, 'Likes tea.'), (2, 'Likes coffee.')) AS v (version, text)`); err != nil {
		t.Fatal(err)
	}
	all, err := api.ListNotes(ctx, connect.NewRequest(&letterativ1.ListNotesRequest{AgentId: ferney.String()}))
	if err != nil || len(all.Msg.GetNotes()) != 1 {
		t.Fatal(all, err)
	}
	mira := all.Msg.GetNotes()[0]
	if mira.GetName() != "Mira" || mira.GetPlatform() != "Telegram" || mira.GetMemory().GetText() != "Likes coffee." || mira.GetMemory().GetVersion() != 2 {
		t.Errorf("%v", mira)
	}
	versions, err := api.ListNotesVersions(ctx, connect.NewRequest(&letterativ1.ListNotesVersionsRequest{AgentId: ferney.String(), PersonId: mira.GetPersonId()}))
	if err != nil || len(versions.Msg.GetVersions()) != 2 || versions.Msg.GetVersions()[1].GetText() != "Likes tea." {
		t.Errorf("%v %v", versions, err)
	}
}

func TestAnAgentHasAModelForPrivateChats(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix)
	ferney := uuid.New()
	if _, err := api.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: ferney.String(), Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en"})); err != nil {
		t.Fatal(err)
	}
	if _, err := c.pool.Exec(ctx, "INSERT INTO providers (id, credential, connected_at) VALUES ('openai', '', now())"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []*letterativ1.ChatModel{{Provider: "openai", Model: "m"}, nil} {
		if _, err := api.SetModel(ctx, connect.NewRequest(&letterativ1.SetModelRequest{AgentId: ferney.String(), Outside: true, Model: m})); err != nil {
			t.Fatal(err)
		}
		watched := c.watch(t, h)
		if !watched.Receive() {
			t.Fatal(watched.Err())
		}
		a := watched.Msg().GetAgents()[0]
		if a.GetModel() != nil || a.GetOutsideModel().GetModel() != m.GetModel() {
			t.Errorf("its models are %v and %v", a.GetModel(), a.GetOutsideModel())
		}
		if to, err := c.models.Target(ctx, ferney, models.Outside); err != nil || to.Model != m.GetModel() {
			t.Errorf("%v %v", to, err)
		}
	}
}
