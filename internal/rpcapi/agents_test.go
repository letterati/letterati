package rpcapi_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// No runner is at work here, so the letter lies there and nobody reads it.
func TestPagesHearOfALetterAtOnce(t *testing.T) {
	c := serve(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix)
	watched, err := api.WatchAgents(ctx, connect.NewRequest(&letterativ1.WatchAgentsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = watched.Close() }()
	if !watched.Receive() || len(watched.Msg().GetAgents()) != 0 {
		t.Fatalf("at first %v %v", watched.Msg(), watched.Err())
	}

	write := func(l *letterativ1.Letter, language string) connect.Code {
		_, err := api.WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{Letter: l, About: "Dry wit.", Language: language, TimeZone: "Asia/Shanghai"}))
		if err == nil {
			return 0
		}
		return connect.CodeOf(err)
	}
	good := &letterativ1.Letter{To: "Ferney", Text: "Hello.\n\nAnd again.", Sign: "Kim", Place: "a train"}
	for name, code := range map[string]connect.Code{
		"no name":             write(&letterativ1.Letter{To: " \n"}, "en"),
		"a name of two lines": write(&letterativ1.Letter{To: "a\nb"}, "en"),
		"a book":              write(&letterativ1.Letter{To: "a", Text: strings.Repeat("x", 50_001)}, "en"),
		"an unknown language": write(good, "xx"),
	} {
		if code != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, code)
		}
	}
	if code := write(good, "en"); code != 0 {
		t.Fatal(code)
	}
	if code := write(good, "en"); code != connect.CodeFailedPrecondition {
		t.Errorf("twice: %v", code)
	}
	if !watched.Receive() || len(watched.Msg().GetAgents()) != 1 {
		t.Fatalf("then %v %v", watched.Msg(), watched.Err())
	}
	a := watched.Msg().GetAgents()[0]
	if a.GetName() != "Ferney" || a.GetAbout() != "Dry wit." || a.GetAwake() || a.Hue != nil || a.GetProblem() != nil {
		t.Errorf("agent %v", a)
	}

	talk, err := letterativ1connect.NewConversationServiceClient(h, c.URL+rpcapi.Prefix).
		WatchConversation(ctx, connect.NewRequest(&letterativ1.WatchConversationRequest{ConversationId: a.GetMainConversationId()}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = talk.Close() }()
	if !talk.Receive() || len(talk.Msg().GetEvents()) != 1 {
		t.Fatalf("events %v %v", talk.Msg(), talk.Err())
	}
	e := talk.Msg().GetEvents()[0]
	if l := e.GetLetter(); e.GetAgentId() != "" || e.GetTimeZone() != "Asia/Shanghai" || l.GetText() != good.GetText() || l.GetSign() != "Kim" || l.GetPlace() != "a train" {
		t.Errorf("event %v", e)
	}
}
