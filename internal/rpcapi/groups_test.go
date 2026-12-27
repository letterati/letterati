package rpcapi_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im/telegram/telegramtest"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

func TestAPageHasGroups(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, base := t.Context(), c.URL+rpcapi.Prefix
	api, talk, people, room := letterativ1connect.NewGroupServiceClient(h, base), letterativ1connect.NewConversationServiceClient(h, base), letterativ1connect.NewAgentServiceClient(h, base), letterativ1connect.NewRoomServiceClient(h, base)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	fails := func(what string, err error, code connect.Code) {
		t.Helper()
		if connect.CodeOf(err) != code {
			t.Errorf("%s: %v", what, err)
		}
	}
	ferney, ada := uuid.NewString(), uuid.NewString()
	for name, id := range map[string]string{"Ferney": ferney, "Ada": ada} {
		_, err := people.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"}))
		must(err)
	}
	_, err := c.pool.Exec(ctx, "UPDATE agents SET awake_at = now()")
	must(err)
	via, garden, n := events.Via{Platform: "telegram", Name: "Telegram"}, rooms.Group{ID: "-100", Name: "Garden"}, 0
	in := func(agent string) {
		t.Helper()
		must(pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
			_, err := rooms.StandInGroup(ctx, tx, rooms.Stood{Agent: uuid.MustParse(agent), Via: via, Group: garden, In: true, By: "mira", Name: "Mira", At: c.clock.Now()}, c.clock.Now())
			return err
		}))
	}
	in(ferney)
	in(ada)
	account := uuid.New()
	_, err = c.pool.Exec(ctx, "INSERT INTO im_accounts (id, agent_id, platform, account, name, handle, credential, connected_at) VALUES ($1, $2, 'telegram', '1', 'Ferney', 'ferney_bot', '', now())", account, ferney)
	must(err)
	says := func(text string) {
		t.Helper()
		n++
		must(pgx.BeginFunc(ctx, c.pool, func(tx pgx.Tx) error {
			return rooms.HearInGroup(ctx, tx, rooms.HeardInGroup{
				Agent: uuid.MustParse(ferney), Account: account, Via: via, Group: garden, By: rooms.Speaker{Key: "mira", Name: "Mira", Handle: "mira_t"}, Text: text, Written: text,
				Topic: &events.Topic{ID: "7", Name: "Beans"}, ID: string(rune('0' + n)), Request: "im:telegram:group:-100:" + string(rune('0'+n)), At: c.clock.Now(),
			}, c.clock.Now())
		}))
	}
	says("May it speak?")
	res, err := api.ListGroups(ctx, connect.NewRequest(&letterativ1.ListGroupsRequest{AgentId: ferney}))
	must(err)
	if len(res.Msg.GetGroups()) != 1 || res.Msg.GetWakes() != 48 {
		t.Fatalf("at first %v", res.Msg)
	}
	id := res.Msg.GetGroups()[0].GetId()
	get := func() *letterativ1.GetGroupResponse {
		t.Helper()
		res, err := api.GetGroup(ctx, connect.NewRequest(&letterativ1.GetGroupRequest{Id: id}))
		must(err)
		return res.Msg
	}
	if g := get(); g.GetGroup().GetName() != "Garden" || g.GetGroup().GetPlatform() != "Telegram" || len(g.GetGroup().GetAgents()) != 2 || g.GetGroup().GetUnread() != 0 || g.GetGroup().GetRecipientId() != "" ||
		g.GetGroup().GetAgents()[0].GetInviter() != "Mira" || !g.GetGroup().GetAgents()[0].GetPresent() || len(g.GetPeople()) != 1 || g.GetPeople()[0].GetHandle() != "mira_t" {
		t.Errorf("the group is %v", g)
	}

	decides := func(agent string, access letterativ1.GroupAccess) error {
		_, err := api.SetGroupAccess(ctx, connect.NewRequest(&letterativ1.SetGroupAccessRequest{Id: id, AgentId: agent, Access: access}))
		return err
	}
	whispers := func(all bool, to ...string) error {
		_, err := talk.Say(ctx, connect.NewRequest(&letterativ1.SayRequest{ConversationId: id, Id: uuid.NewString(), Text: "Be kind.", TimeZone: "UTC", To: to, ToAll: all}))
		return err
	}
	must(decides(ferney, letterativ1.GroupAccess_GROUP_ACCESS_ALLOWED))
	fails("to one that may not speak", whispers(false, ada), connect.CodeInvalidArgument)
	must(decides(ada, letterativ1.GroupAccess_GROUP_ACCESS_ALLOWED))
	fails("to nobody", whispers(false), connect.CodeInvalidArgument)
	fails("to both", whispers(false, ferney, ada), connect.CodeInvalidArgument)
	fails("to all", whispers(true), connect.CodeInvalidArgument)
	must(whispers(false, ada))
	says("Thank you.")
	_, err = room.SetRecipient(ctx, connect.NewRequest(&letterativ1.SetRecipientRequest{RoomId: id, MemberId: ada}))
	must(err)
	_, err = room.Stop(ctx, connect.NewRequest(&letterativ1.StopRequest{RoomId: id}))
	must(err)
	if g := get().GetGroup(); g.GetRecipientId() != ada || g.GetUnread() != 1 || g.GetAgents()[0].GetAccess() != letterativ1.GroupAccess_GROUP_ACCESS_ALLOWED {
		t.Errorf("then it is %v", g)
	}
	said, err := talk.ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: id}))
	must(err)
	var messages []*letterativ1.Event
	for _, e := range said.Msg.GetEvents() {
		if e.GetMessage() != nil {
			messages = append(messages, e)
		}
	}
	if len(messages) != 3 || messages[0].GetMessage().GetTopic() != "Beans" || messages[0].GetAgentId() != get().GetPeople()[0].GetId() || !messages[1].GetMessage().GetWhisper() {
		t.Errorf("said was %v", messages)
	}

	// It is no room, and nothing of one can be done with it.
	_, err = room.Rename(ctx, connect.NewRequest(&letterativ1.RenameRequest{RoomId: id, Topic: "Mine"}))
	fails("another name", err, connect.CodeFailedPrecondition)
	stream := c.watch(t, h)
	stream.Receive()
	if all := stream.Msg().GetRooms(); len(all) != 0 {
		t.Errorf("there are rooms: %v", all)
	}

	writes := func(text string, on int32) error {
		_, err := api.SetGroupMemory(ctx, connect.NewRequest(&letterativ1.SetGroupMemoryRequest{Id: id, AgentId: ferney, Text: text, BasedOn: on}))
		return err
	}
	must(writes("They grow beans.", 0))
	c.clock.Advance(time.Second)
	fails("over what they did not see", writes("Nothing.", 0), connect.CodeAborted)
	kept, err := api.GetGroupMemory(ctx, connect.NewRequest(&letterativ1.GetGroupMemoryRequest{Id: id, AgentId: ferney}))
	must(err)
	if v := kept.Msg.GetVersions(); len(v) != 1 || v[0].GetText() != "They grow beans." || kept.Msg.GetMax() == 0 {
		t.Errorf("it keeps %v", kept.Msg)
	}

	_, gone := api.GetGroup(ctx, connect.NewRequest(&letterativ1.GetGroupRequest{Id: ferney}))
	fails("no group", gone, connect.CodeNotFound)
	fails("no agent there", decides(uuid.NewString(), letterativ1.GroupAccess_GROUP_ACCESS_MUTED), connect.CodeNotFound)
	fails("an access there is none of", decides(ferney, 9), connect.CodeInvalidArgument)
	_, err = api.SetGroupRules(ctx, connect.NewRequest(&letterativ1.SetGroupRulesRequest{AgentId: ferney, Wakes: 0}))
	fails("no number", err, connect.CodeInvalidArgument)
}

// Two bots are in a small group on Telegram, where each knows a message by another
// number, and it becomes a big one, where it is the same for both.
func TestAGroupOnTelegram(t *testing.T) {
	c := serve(t)
	c.carries(t)
	_, h := c.page()
	c.login(t, h)
	ctx, base := t.Context(), c.URL+rpcapi.Prefix
	api, bots := letterativ1connect.NewGroupServiceClient(h, base), letterativ1connect.NewIMServiceClient(h, base)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	until := func(what string, so func() bool) {
		t.Helper()
		for i := 0; !so(); i++ {
			if i > 5000 {
				t.Fatalf("never: %s", what)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	count := func(what string) (n int) {
		t.Helper()
		must(c.pool.QueryRow(ctx, "SELECT count(*) FROM "+what).Scan(&n))
		return n
	}
	const kim, mira = 7, 8
	tokens := map[string]string{uuid.NewString(): "4242:made-up-for-tests", uuid.NewString(): "4343:made-up-for-tests"}
	for agent, token := range tokens {
		_, err := letterativ1connect.NewAgentServiceClient(h, base).WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: agent, Letter: &letterativ1.Letter{To: "Bot" + token[:4], Text: "Hello."}, Language: "en"}))
		must(err)
		_, err = c.pool.Exec(ctx, "UPDATE agents SET awake_at = now()")
		must(err)
		account, err := strconv.ParseInt(token[:4], 10, 64)
		must(err)
		c.bots.Add(token, telegramtest.Bot{ID: account, Name: "Bot" + token[:4], User: "bot_" + token[:4]})
		_, err = bots.ConnectTelegram(ctx, connect.NewRequest(&letterativ1.ConnectTelegramRequest{AgentId: agent, Token: token}))
		must(err)
		link, err := bots.CreateIMLink(ctx, connect.NewRequest(&letterativ1.CreateIMLinkRequest{AgentId: agent, Platform: "telegram"}))
		must(err)
		_, secret, _ := strings.Cut(link.Msg.GetUrl(), "?start=")
		c.bots.Write(token, telegramtest.Private(1, kim, map[string]any{"text": "/start " + secret}))
	}
	groups := func(agent string) []*letterativ1.Group {
		t.Helper()
		res, err := api.ListGroups(ctx, connect.NewRequest(&letterativ1.ListGroupsRequest{AgentId: agent}))
		must(err)
		return res.Msg.GetGroups()
	}
	deaf := func(agent string) int {
		t.Helper()
		res, err := api.ListGroups(ctx, connect.NewRequest(&letterativ1.ListGroupsRequest{AgentId: agent}))
		must(err)
		return len(res.Msg.GetDeaf())
	}
	here := func(g *letterativ1.Group, agent string) *letterativ1.GroupAgent {
		for _, a := range g.GetAgents() {
			if a.GetAgentId() == agent {
				return a
			}
		}
		return nil
	}
	until("both know the user", func() bool { return count("im_accounts WHERE peer_id IS NOT NULL") == 2 })
	for _, token := range tokens {
		c.bots.Invite(token, telegramtest.Group{ID: -5, Title: "Garden"}, kim)
	}
	until("both are in the group", func() bool { return count("group_agents WHERE present") == 2 })
	var id string
	for agent := range tokens {
		g := groups(agent)[0]
		if id = g.GetId(); !here(g, agent).GetInvitedByUser() || g.GetName() != "Garden" {
			t.Errorf("it is %v", g)
		}
		_, err := api.SetGroupAccess(ctx, connect.NewRequest(&letterativ1.SetGroupAccessRequest{Id: id, AgentId: agent, Access: letterativ1.GroupAccess_GROUP_ACCESS_ALLOWED}))
		must(err)
	}
	c.bots.Say(-5, mira, map[string]any{"text": "One."})
	c.bots.Say(-5, mira, map[string]any{"text": "One."}) // she says so twice, at the same moment
	c.bots.Say(-5, kim, map[string]any{"text": "Two."})
	c.bots.Upgrade(-5, -1005)
	c.bots.Say(-1005, mira, map[string]any{"text": "Three."})
	c.bots.Say(-1005, mira, map[string]any{"text": "Four."})
	until("all is heard", func() bool { return count("group_messages") == 10 })
	res, err := letterativ1connect.NewConversationServiceClient(h, base).ListEvents(ctx, connect.NewRequest(&letterativ1.ListEventsRequest{ConversationId: id}))
	must(err)
	var said []string
	for _, e := range res.Msg.GetEvents() {
		if m := e.GetMessage(); m != nil {
			said = append(said, m.GetText())
		}
	}
	slices.Sort(said) // the bots are not in step
	if got := strings.Join(said, " "); got != "Four. One. One. Three. Two." || count("group_chats WHERE chat_id = '-1005'") != 1 {
		t.Errorf("said was %q", got)
	}
	for agent, token := range tokens {
		all := groups(agent)
		if len(all) != 1 || all[0].GetId() != id || here(all[0], agent).GetAccess() != letterativ1.GroupAccess_GROUP_ACCESS_ALLOWED || !here(all[0], agent).GetPresent() {
			t.Errorf("then it is %v", all)
		}
		until("it is known that it does not hear all", func() bool { return deaf(agent) == 1 })
		c.bots.Change(token, func(b *telegramtest.Bot) { b.Hears = true })
		_, err := api.CheckGroupHearing(ctx, connect.NewRequest(&letterativ1.CheckGroupHearingRequest{AgentId: agent}))
		must(err)
		if n := deaf(agent); n != 0 {
			t.Errorf("deaf on %d", n)
		}
		_, err = api.SetGroupAccess(ctx, connect.NewRequest(&letterativ1.SetGroupAccessRequest{Id: id, AgentId: agent, Access: letterativ1.GroupAccess_GROUP_ACCESS_BLOCKED}))
		must(err)
		until("it leaves", func() bool { return !here(groups(agent)[0], agent).GetPresent() })
	}
}
