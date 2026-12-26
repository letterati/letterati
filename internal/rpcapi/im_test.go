package rpcapi_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/im/lark/larktest"
	"github.com/letterati/letterati/internal/im/telegram/telegramtest"
	"github.com/letterati/letterati/internal/rpcapi"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// carries has what is said on platforms go to and fro.
func (c *core) carries(t *testing.T) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { c.im.Run(ctx) })
	running.Go(func() { c.scans.Run(ctx) })
	t.Cleanup(func() { stop(); running.Wait() })
}

func TestABotOnTelegram(t *testing.T) {
	c := serve(t)
	c.carries(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewIMServiceClient(h, c.URL+rpcapi.Prefix)
	ferney, voltaire := uuid.NewString(), uuid.NewString()
	for id, name := range map[string]string{ferney: "Ferney", voltaire: "Voltaire"} {
		if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
			WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: id, Letter: &letterativ1.Letter{To: name, Text: "Hello."}, Language: "en"})); err != nil {
			t.Fatal(err)
		}
	}
	connects := func(agent, token string) error {
		_, err := api.ConnectTelegram(ctx, connect.NewRequest(&letterativ1.ConnectTelegramRequest{AgentId: agent, Token: token}))
		if err != nil && strings.Contains(err.Error(), "made-up") {
			t.Error("the answer has the token")
		}
		return err
	}
	kind := func(err error) *letterativ1.IMError {
		if e, ok := err.(*connect.Error); ok && len(e.Details()) == 1 { //nolint:errorlint // a client returns no other
			if d, err := e.Details()[0].Value(); err == nil {
				return d.(*letterativ1.IMError)
			}
		}
		return &letterativ1.IMError{}
	}
	const token = "4242:made-up-for-tests"
	if err := connects(ferney, token); kind(err).GetKind() != letterativ1.IMError_KIND_CREDENTIAL {
		t.Errorf("nobody's token: %v", err)
	}
	c.bots.Add(token, telegramtest.Bot{ID: 4242, Name: "Ferney", User: "ferney_bot"})
	if err := connects(ferney, token); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("for one that has not woken: %v", err)
	}
	if _, err := c.pool.Exec(ctx, "UPDATE agents SET awake_at = now()"); err != nil {
		t.Fatal(err)
	}
	if err := connects(ferney, token); err != nil {
		t.Fatal(err)
	}
	if err := connects(voltaire, token); kind(err).GetKind() != letterativ1.IMError_KIND_TAKEN || kind(err).GetAgent() != "Ferney" {
		t.Errorf("the same bot: %v", err)
	}
	c.bots.Next("getMe", telegramtest.HangUp)
	if err := connects(voltaire, token); kind(err).GetKind() != letterativ1.IMError_KIND_UNREACHABLE {
		t.Errorf("out of reach: %v", err)
	}
	account := func() *letterativ1.IMAccount {
		t.Helper()
		res, err := api.ListIMPlatforms(ctx, connect.NewRequest(&letterativ1.ListIMPlatformsRequest{AgentId: ferney}))
		if err != nil || len(res.Msg.GetPlatforms()) != 2 || res.Msg.GetPlatforms()[1].GetName() != "Telegram" {
			t.Fatalf("%v, %v", res, err)
		}
		return res.Msg.GetPlatforms()[1].GetAccount()
	}
	if a := account(); a.GetHandle() != "ferney_bot" || a.GetPeer() != nil || a.GetProblem() != 0 {
		t.Errorf("%v", a)
	}

	stream := c.watch(t, h)
	stream.Receive()
	was := stream.Msg().GetIm()
	link, err := api.CreateIMLink(ctx, connect.NewRequest(&letterativ1.CreateIMLinkRequest{AgentId: ferney, Platform: "telegram"}))
	if err != nil {
		t.Fatal(err)
	}
	secret, ok := strings.CutPrefix(link.Msg.GetUrl(), "https://t.me/ferney_bot?start=")
	if !ok || !link.Msg.GetExpiresAt().AsTime().Equal(c.clock.Now().Add(10*time.Minute)) {
		t.Errorf("%v", link.Msg)
	}
	c.bots.Write(token, telegramtest.Private(1, 7, map[string]any{"text": "/start " + secret}), telegramtest.Private(2, 7, map[string]any{"text": "Hello."}))
	// The pages are told, and with the message where it came from.
	for heard := false; !heard; {
		if !stream.Receive() {
			t.Fatal(stream.Err())
		}
		for _, e := range stream.Msg().GetEvents() {
			if m := e.GetMessage(); m.GetText() == "Hello." {
				heard = m.GetVia() == "Telegram" && e.GetAgentId() == "" && e.GetSentId() == ""
			}
		}
		if heard && stream.Msg().GetIm() == was {
			t.Error("the pages do not learn that somebody was paired")
		}
	}
	if a := account(); a.GetPeer().GetHandle() != "kim_7" || a.GetPairedAt() == nil {
		t.Errorf("%v", a)
	}
	if _, err := api.UnpairIM(ctx, connect.NewRequest(&letterativ1.UnpairIMRequest{AgentId: ferney, Platform: "telegram"})); err != nil || account().GetPeer() != nil {
		t.Errorf("%v", err)
	}
	disconnects := func() error {
		_, err := api.DisconnectIM(ctx, connect.NewRequest(&letterativ1.DisconnectIMRequest{AgentId: ferney, Platform: "telegram"}))
		return err
	}
	if err := disconnects(); err != nil || account() != nil {
		t.Errorf("%v", err)
	}
	if err := disconnects(); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("twice: %v", err)
	}
	if _, err := api.CreateIMLink(ctx, connect.NewRequest(&letterativ1.CreateIMLinkRequest{AgentId: ferney, Platform: "telegram"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a link to none: %v", err)
	}
}

func TestABotOnLark(t *testing.T) {
	c := serve(t)
	c.carries(t)
	_, h := c.page()
	c.login(t, h)
	ctx, api := t.Context(), letterativ1connect.NewIMServiceClient(h, c.URL+rpcapi.Prefix)
	agent := uuid.NewString()
	if _, err := letterativ1connect.NewAgentServiceClient(h, c.URL+rpcapi.Prefix).
		WriteFirstLetter(ctx, connect.NewRequest(&letterativ1.WriteFirstLetterRequest{AgentId: agent, Letter: &letterativ1.Letter{To: "Ferney", Text: "Hello."}, Language: "en"})); err != nil {
		t.Fatal(err)
	}
	begins := func() error {
		_, err := api.BeginLarkScan(ctx, connect.NewRequest(&letterativ1.BeginLarkScanRequest{AgentId: agent}))
		return err
	}
	chooses := func(platform string) error {
		_, err := api.ChooseIMPlatform(ctx, connect.NewRequest(&letterativ1.ChooseIMPlatformRequest{AgentId: agent, Platform: platform}))
		return err
	}
	look := func() (*letterativ1.IMPlatform, string) {
		t.Helper()
		res, err := api.ListIMPlatforms(ctx, connect.NewRequest(&letterativ1.ListIMPlatformsRequest{AgentId: agent}))
		if err != nil || res.Msg.GetPlatforms()[0].GetId() != "lark" || res.Msg.GetPlatforms()[1].GetScan() != nil {
			t.Fatalf("%v, %v", res, err)
		}
		return res.Msg.GetPlatforms()[0], res.Msg.GetChosen()
	}
	if err := begins(); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("for one that has not woken: %v", err)
	}
	if _, err := c.pool.Exec(ctx, "UPDATE agents SET awake_at = now()"); err != nil {
		t.Fatal(err)
	}
	c.larks.Next("/oauth/v1/app/registration", larktest.HangUp)
	if err := begins(); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("out of reach: %v", err)
	}
	if p, _ := look(); p.GetName() != "Lark / 飞书" || p.GetScan() != nil || p.GetAccount() != nil {
		t.Errorf("%v", p)
	}
	if err := begins(); err != nil {
		t.Fatal(err)
	}
	if p, _ := look(); p.GetScan().GetState() != letterativ1.IMScan_STATE_WAITING || !strings.HasPrefix(p.GetScan().GetUrl(), "https://open.feishu.cn/") || !p.GetScan().GetExpiresAt().AsTime().Equal(c.clock.Now().Add(10*time.Minute)) {
		t.Errorf("%v", p)
	}
	// The pages are told how it ends, without asking.
	stream := c.watch(t, h)
	stream.Receive()
	ends := func(so func(p *letterativ1.IMPlatform) bool) {
		t.Helper()
		for {
			c.clock.Advance(5 * time.Second)
			if !stream.Receive() {
				t.Fatal(stream.Err())
			}
			if p, _ := look(); so(p) {
				return
			}
		}
	}
	c.larks.Say("access_denied")
	ends(func(p *letterativ1.IMPlatform) bool {
		return p.GetScan().GetState() == letterativ1.IMScan_STATE_DECLINED
	})
	if err := begins(); err != nil {
		t.Fatal(err)
	}
	c.larks.Agree(larktest.Lark)
	// The bot is soon called as the agent is, whatever it was called when it was made.
	ends(func(p *letterativ1.IMPlatform) bool {
		return p.GetAccount().GetPairedAt() != nil && p.GetScan() == nil && p.GetAccount().GetName() == "Ferney"
	})
	p, _ := look()
	if a := p.GetAccount(); p.GetName() != "Lark" || a.GetPeer() == nil || a.GetPeer().GetName()+a.GetPeer().GetHandle() != "" {
		t.Errorf("%v", a)
	}
	if err := chooses("telegram"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("one where nobody is paired: %v", err)
	}
	if err := chooses("lark"); err != nil {
		t.Error(err)
	}
	if _, err := api.DisconnectIM(ctx, connect.NewRequest(&letterativ1.DisconnectIMRequest{AgentId: agent, Platform: "lark"})); err != nil {
		t.Error(err)
	}
	if p, chosen := look(); p.GetAccount() != nil || chosen != "lark" {
		t.Errorf("%v, chosen %q", p, chosen)
	}
}
