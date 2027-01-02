package rpcapi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/llm"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/voices"
	"github.com/letterati/letterati/internal/wake"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type agentService struct{ Options }

// agent is one as a page knows it, with the lists of models it has of its own, how those it
// talks with were arranged, and its voices.
func (o Options) agent(a agents.Agent, lists models.Lists, speak []voices.Voice) *letterativ1.Agent {
	own := lists.Own[a.ID]
	out := &letterativ1.Agent{
		Id: a.ID.String(), Name: a.Name, About: a.About, Awake: a.Awake, MainConversationId: a.Conversation.String(),
		Language: a.Language, UserName: a.UserName, Handle: a.Handle, Version: int32(a.Version), //nolint:gosec // counted in 32 bits
		Unread:             int32(a.Unread), //nolint:gosec // counted in 32 bits
		SeesAgentlessRooms: a.SeesAgentless,
	}
	if list, is := own[models.Chat]; is {
		out.Chat = o.modelList(list)
	}
	if list, is := own[models.Search]; is {
		out.Search = o.modelList(list)
	}
	if list, is := own[models.Draw]; is {
		out.Draw = o.modelList(list)
	}
	if list, is := own[models.Outside]; is {
		out.Outside = o.modelList(list)
	}
	if list, is := own[models.Background]; is {
		out.Background = o.modelList(list)
	}
	if arranged, is := lists.Arranged[a.ID]; is {
		out.Arranged = &letterativ1.ModelArrangement{List: o.modelList(arranged.Models), ByAgent: arranged.ByAgent, At: timestamppb.New(arranged.At)}
	}
	for _, v := range speak {
		out.Voices = append(out.Voices, &letterativ1.Voice{Provider: v.Provider, Id: v.ID, Name: v.Name})
	}
	if a.Avatar != uuid.Nil {
		out.AvatarFileId = a.Avatar.String()
	}
	if a.Hue != nil {
		hue := int32(*a.Hue) //nolint:gosec // 0 to 359
		out.Hue = &hue
	}
	if now := o.Runner.Work(a.Member); !now.Since.IsZero() {
		out.WorkingSince, out.WorkingIn, out.Doing = timestamppb.New(now.Since), now.Space, doings[now.Doing]
	}
	if !a.DormantSince.IsZero() {
		out.DormantSince = timestamppb.New(a.DormantSince)
	}
	if !a.GoodbyeAt.IsZero() {
		out.GoodbyeAt = timestamppb.New(a.GoodbyeAt)
	}
	out.Problem = problem(a.Problem)
	return out
}

var doings = map[wake.Doing]letterativ1.Doing{
	wake.Searching: letterativ1.Doing_DOING_SEARCHING,
	wake.Drawing:   letterativ1.Doing_DOING_DRAWING,
	wake.Running:   letterativ1.Doing_DOING_RUNNING,
	wake.Busy:      letterativ1.Doing_DOING_BUSY,
}

func problem(p *agents.Problem) *letterativ1.ModelProblem {
	if p == nil {
		return nil
	}
	out := modelProblem(&llm.Error{Kind: p.Kind, Provider: p.Provider, Name: p.Name})
	out.Detail = p.Detail
	return out
}

func (s *agentService) WriteFirstLetter(ctx context.Context, req *connect.Request[letterativ1.WriteFirstLetterRequest]) (*connect.Response[letterativ1.WriteFirstLetterResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	model := target(req.Msg.GetModel())
	if model != nil {
		if err := s.Models.Tried(ctx, *model); err != nil {
			return nil, modelError(err)
		}
	}
	own := space.Own{New: newMachines[req.Msg.GetNewMachine()]}
	if raw := req.Msg.GetSpaceId(); raw != "" {
		if own.Space, err = uuid.Parse(raw); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	}
	l := req.Msg.GetLetter()
	err = s.Agents.Write(ctx, agents.First{
		Agent: id, Model: model,
		Letter: events.Letter{To: l.GetTo(), Text: l.GetText(), Sign: l.GetSign(), Place: l.GetPlace()},
		About:  req.Msg.GetAbout(), Language: req.Msg.GetLanguage(), TZ: req.Msg.GetTimeZone(),
		Own: own,
	})
	if err != nil {
		if out := spaceError(err); connect.CodeOf(out) != connect.CodeUnknown {
			return nil, out
		}
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.WriteFirstLetterResponse{}), nil
}

var newMachines = map[letterativ1.NewMachine]space.NewMachine{
	letterativ1.NewMachine_NEW_MACHINE_CONTAINER: space.NewContainer,
	letterativ1.NewMachine_NEW_MACHINE_KIBOTOS:   space.NewWorkspace,
}

func (s *agentService) WithdrawLetter(ctx context.Context, req *connect.Request[letterativ1.WithdrawLetterRequest]) (*connect.Response[letterativ1.WithdrawLetterResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.Withdraw(ctx, id); err != nil {
		return nil, agentError(err)
	}
	s.Spaces.Notify() // it may have had some
	return connect.NewResponse(&letterativ1.WithdrawLetterResponse{}), nil
}

func (s *agentService) Change(ctx context.Context, req *connect.Request[letterativ1.ChangeRequest]) (*connect.Response[letterativ1.ChangeResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	to := agents.Self{Name: req.Msg.GetName(), About: req.Msg.GetAbout(), UserName: req.Msg.GetUserName()}
	if err := s.Agents.Change(ctx, id, to, req.Msg.Handle, int(req.Msg.GetVersion())); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.ChangeResponse{}), nil
}

func (s *agentService) CompareVersion(ctx context.Context, req *connect.Request[letterativ1.CompareVersionRequest]) (*connect.Response[letterativ1.CompareVersionResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := s.Agents.Versions(ctx, id)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(v agents.Version) bool { return v.Version == int(req.Msg.GetVersion()) })
	if i < 0 {
		return nil, agentError(agents.ErrNoVersion)
	}
	return connect.NewResponse(&letterativ1.CompareVersionResponse{About: pieces(all[i].About, all[0].About)}), nil
}

// pieces are two texts at once, as agents.Pieces compares them.
func pieces(was, now string) (out []*letterativ1.TextPiece) {
	for _, p := range agents.Pieces(was, now) {
		one := &letterativ1.TextPiece{Text: p.Text}
		if p.Gone {
			one.Kind = letterativ1.TextPiece_KIND_REMOVED
		} else if p.New {
			one.Kind = letterativ1.TextPiece_KIND_ADDED
		}
		out = append(out, one)
	}
	return out
}

func (s *agentService) RestoreVersion(ctx context.Context, req *connect.Request[letterativ1.RestoreVersionRequest]) (*connect.Response[letterativ1.RestoreVersionResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.Restore(ctx, id, int(req.Msg.GetVersion()), int(req.Msg.GetCurrentVersion())); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.RestoreVersionResponse{}), nil
}

func (s *agentService) SetHue(ctx context.Context, req *connect.Request[letterativ1.SetHueRequest]) (*connect.Response[letterativ1.SetHueResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	var hue *int
	if req.Msg.Hue != nil {
		one := int(req.Msg.GetHue())
		hue = &one
	}
	if err := s.Agents.Recolour(ctx, id, hue); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.SetHueResponse{}), nil
}

func (s *agentService) Pause(ctx context.Context, req *connect.Request[letterativ1.PauseRequest]) (*connect.Response[letterativ1.PauseResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.Pause(ctx, id); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.PauseResponse{}), nil
}

func (s *agentService) Resume(ctx context.Context, req *connect.Request[letterativ1.ResumeRequest]) (*connect.Response[letterativ1.ResumeResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.Resume(ctx, id); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.ResumeResponse{}), nil
}

func (s *agentService) SayGoodbye(ctx context.Context, req *connect.Request[letterativ1.SayGoodbyeRequest]) (*connect.Response[letterativ1.SayGoodbyeResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.SayGoodbye(ctx, id, req.Msg.GetText(), req.Msg.GetTimeZone()); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.SayGoodbyeResponse{}), nil
}

func (s *agentService) Meet(ctx context.Context, req *connect.Request[letterativ1.MeetRequest]) (*connect.Response[letterativ1.MeetResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.Meet(ctx, id); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.MeetResponse{}), nil
}

func (s *agentService) ListVersions(ctx context.Context, req *connect.Request[letterativ1.ListVersionsRequest]) (*connect.Response[letterativ1.ListVersionsResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := s.Agents.Versions(ctx, id)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListVersionsResponse{}
	for _, v := range all {
		res.Versions = append(res.Versions, &letterativ1.AgentVersion{
			Version: int32(v.Version), Name: v.Name, About: v.About, UserName: v.UserName, BySelf: v.BySelf, At: timestamppb.New(v.At), RestoredVersion: int32(v.Restored), //nolint:gosec // stored in 32 bits
		})
	}
	return connect.NewResponse(res), nil
}

func target(m *letterativ1.ChosenModel) *llm.Target {
	if m == nil {
		return nil
	}
	return &llm.Target{Provider: m.GetProvider(), Model: m.GetModel(), Effort: m.GetEffort()}
}

func (s *agentService) SetSeesAgentlessRooms(ctx context.Context, req *connect.Request[letterativ1.SetSeesAgentlessRoomsRequest]) (*connect.Response[letterativ1.SetSeesAgentlessRoomsResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.SetSeesAgentless(ctx, id, req.Msg.GetSees()); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.SetSeesAgentlessRoomsResponse{}), nil
}

func (s *agentService) SetLanguage(ctx context.Context, req *connect.Request[letterativ1.SetLanguageRequest]) (*connect.Response[letterativ1.SetLanguageResponse], error) {
	id, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.SetLanguage(ctx, id, req.Msg.GetLanguage()); err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.SetLanguageResponse{}), nil
}

func (s *agentService) TryAgain(ctx context.Context, _ *connect.Request[letterativ1.TryAgainRequest]) (*connect.Response[letterativ1.TryAgainResponse], error) {
	if err := s.Agents.TryAgain(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.TryAgainResponse{}), nil
}

func agentError(err error) error {
	switch {
	case errors.Is(err, rooms.ErrFiles), errors.Is(err, agents.ErrMoved):
		return connect.NewError(connect.CodeAborted, err)
	case errors.Is(err, agents.ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, agents.ErrReserved):
		return connect.NewError(connect.CodeOutOfRange, err)
	case errors.Is(err, agents.ErrTaken):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, agents.ErrNoVersion):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, agents.ErrExists), errors.Is(err, agents.ErrNobody):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return modelError(err)
}

type conversationService struct{ Options }

// pageSize is how many events a page is given at a time.
const pageSize = 60

func (s *conversationService) ListEvents(ctx context.Context, req *connect.Request[letterativ1.ListEventsRequest]) (*connect.Response[letterativ1.ListEventsResponse], error) {
	id, err := uuid.Parse(req.Msg.GetConversationId())
	if err != nil || req.Msg.GetBefore() < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no such conversation or event"))
	}
	found, more, err := events.Before(ctx, s.Pool, id, req.Msg.GetBefore(), pageSize)
	if err != nil {
		return nil, err
	}
	out, err := s.events(ctx, found)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.ListEventsResponse{Events: out, More: more}), nil
}

func (s *conversationService) Say(ctx context.Context, req *connect.Request[letterativ1.SayRequest]) (*connect.Response[letterativ1.SayResponse], error) {
	conversation, err := uuid.Parse(req.Msg.GetConversationId())
	id, err2 := uuid.Parse(req.Msg.GetId())
	if err := errors.Join(err, err2); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	to, err := parse(req.Msg.GetTo()...)
	if err != nil {
		return nil, err
	}
	files, err := parse(req.Msg.GetFileIds()...)
	if err != nil {
		return nil, err
	}
	said := agents.Said{Conversation: conversation, ID: id, Text: req.Msg.GetText(), TZ: req.Msg.GetTimeZone(), To: to, All: req.Msg.GetToAll(), Files: files}
	if said.Marks, err = marksOf(req.Msg.GetMarks()); err != nil {
		return nil, err
	}
	if to := req.Msg.GetReplyTo(); to != 0 {
		said.ReplyTo = &rooms.ReplyTo{Event: to}
	}
	if said.Joining, err = parse(req.Msg.GetJoiningAgentIds()...); err != nil {
		return nil, err
	}
	if one := req.Msg.GetJoiningCodingAgent(); one != nil {
		o, err := joining(one)
		if err != nil {
			return nil, err
		}
		coming, err := s.Coding.Coming(ctx, conversation, o)
		if err != nil {
			return nil, codingError(err)
		}
		said.JoiningCoding = &coming
	}
	if err := s.Agents.Say(ctx, said); err != nil && said.JoiningCoding != nil {
		return nil, codingError(err)
	} else if err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.SayResponse{}), nil
}

func (s *conversationService) MarkRead(ctx context.Context, req *connect.Request[letterativ1.MarkReadRequest]) (*connect.Response[letterativ1.MarkReadResponse], error) {
	id, err := uuid.Parse(req.Msg.GetConversationId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.Agents.MarkRead(ctx, id, req.Msg.GetEventId()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.MarkReadResponse{}), nil
}

func (s *conversationService) SetReaction(ctx context.Context, req *connect.Request[letterativ1.SetReactionRequest]) (*connect.Response[letterativ1.SetReactionResponse], error) {
	conversation, err := uuid.Parse(req.Msg.GetConversationId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, last, err := s.Rooms.SetReaction(ctx, conversation, req.Msg.GetEventId(), req.Msg.GetEmoji(), req.Msg.GetOn(), req.Msg.GetTimeZone())
	if errors.Is(err, rooms.ErrNobody) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if err != nil {
		return nil, agentError(err)
	}
	return connect.NewResponse(&letterativ1.SetReactionResponse{Reactions: reactions(all), LastEvent: last}), nil
}

func (s *conversationService) events(ctx context.Context, found []events.Event) ([]*letterativ1.Event, error) {
	list, err := s.Agents.List(ctx)
	if err != nil {
		return nil, err
	}
	return s.told(ctx, found, list)
}

// told is what a page is told of what happened. What happened in no
// conversation is not for it.
func (o Options) told(ctx context.Context, found []events.Event, list []agents.Agent) ([]*letterativ1.Event, error) {
	var out []*letterativ1.Event
	// An edit is told as the message it is of, and messages as they are now.
	messageOf, edited, err := o.edits(ctx, found)
	if err != nil {
		return nil, err
	}
	changed, err := events.Now(ctx, o.Pool, edited)
	if err != nil {
		return nil, err
	}
	found = slices.Clone(found)
	latest, err := events.Now(ctx, o.Pool, found)
	if err != nil {
		return nil, err
	}
	// Events name members; a page knows agents and coding agents.
	var members []uuid.UUID
	for _, e := range edited {
		named, err := e.Members()
		if err != nil {
			return nil, err
		}
		members = append(members, named...)
	}
	for _, e := range found {
		named, err := e.Members()
		if err != nil {
			return nil, err
		}
		members = append(members, named...)
	}
	agentOf, who := map[uuid.UUID]string{}, map[uuid.UUID]dbq.WhoMembersAreRow{}
	if len(members) > 0 {
		rows, err := dbq.New(o.Pool).WhoMembersAre(ctx, members)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			who[r.ID] = r
			if r.Coding || isAgent(list, r.Who) {
				agentOf[r.ID] = r.Who.String()
			}
		}
	}
	// What is on the messages is told as it is now, also with a reaction from before that.
	var messages []int64
	on := map[int64]int64{}
	for _, e := range found {
		switch e.Kind {
		case events.KindLetter, events.KindMessage:
			on[e.ID] = e.ID
		case events.KindReaction:
			var r events.Reaction
			if err := e.Decode(&r); err != nil {
				return nil, err
			}
			on[e.ID] = r.Of.Event
		case events.KindIM:
			var n events.IM
			if err := e.Decode(&n); err != nil {
				return nil, err
			}
			if n.Of == nil {
				continue
			}
			on[e.ID] = n.Of.Event // one that did not arrive is not there any more
		default:
			continue
		}
		messages = append(messages, on[e.ID])
	}
	standing, err := events.Reactions(ctx, o.Pool, messages...)
	if err != nil {
		return nil, err
	}
	asked, err := o.secretsOf(ctx, found)
	if err != nil {
		return nil, err
	}
	for _, e := range found {
		if e.Conversation == uuid.Nil {
			continue
		}
		if e.Kind == events.KindEdited {
			i := slices.IndexFunc(edited, func(m events.Event) bool { return m.ID == messageOf[e.ID] })
			if i < 0 {
				continue
			}
			of, err := event(edited[i], agentOf, who)
			if err != nil {
				return nil, err
			}
			of.GetMessage().Edited = changed[edited[i].ID]
			out = append(out, &letterativ1.Event{
				Id: e.ID, AgentId: of.GetAgentId(), At: timestamppb.New(e.At), TimeZone: e.TZ, ConversationId: e.Conversation.String(),
				Body: &letterativ1.Event_Edited{Edited: &letterativ1.Edited{EventId: edited[i].ID, Message: of.GetMessage()}},
			})
			continue
		}
		one, err := event(e, agentOf, who)
		if err != nil {
			return nil, err
		}
		if m := one.GetMessage(); m != nil {
			m.Edited = latest[e.ID]
		}
		if e.Kind == events.KindSecret || e.Kind == events.KindSecretSettled {
			var s events.Secret
			if err := e.Decode(&s); err != nil {
				return nil, err
			}
			if one.Body = (&letterativ1.Event_Secret{Secret: asked[s.Request]}); e.Kind == events.KindSecretSettled {
				one.Body = &letterativ1.Event_SecretSettled{SecretSettled: asked[s.Request]}
			}
		}
		switch message := on[e.ID]; {
		case message == e.ID:
			one.Reactions = reactions(standing[message])
		case message != 0:
			one.Body = &letterativ1.Event_Reacted{Reacted: &letterativ1.Reacted{EventId: message, Reactions: reactions(standing[message])}}
		}
		out = append(out, one)
	}
	return out, nil
}

// edits are the messages that some events are edits of, and which edit is of which.
func (o Options) edits(ctx context.Context, found []events.Event) (map[int64]int64, []events.Event, error) {
	messageOf := map[int64]int64{}
	var ids []int64
	for _, e := range found {
		if e.Kind != events.KindEdited {
			continue
		}
		var m events.Edited
		if err := e.Decode(&m); err != nil {
			return nil, nil, err
		}
		messageOf[e.ID], ids = m.Of.Event, append(ids, m.Of.Event)
	}
	if len(ids) == 0 {
		return nil, nil, nil
	}
	rows, err := dbq.New(o.Pool).EventsByID(ctx, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("what was edited: %w", err)
	}
	all := make([]events.Event, len(rows))
	for i, r := range rows {
		all[i] = events.FromRow(r.Event, r.Author)
		all[i].ByUser, all[i].ByExternal = r.ByUser, r.ByExternal
	}
	return messageOf, all, nil
}

// reactions are those on a message.
func reactions(all []events.Standing) []*letterativ1.Reaction {
	var out []*letterativ1.Reaction
	for _, one := range all {
		r := &letterativ1.Reaction{Emoji: one.Emoji, Files: filesOf(one.Pictures)}
		if !one.ByUser {
			r.AgentId = one.Author.String()
		}
		out = append(out, r)
	}
	return out
}

// marksOf are those that a page found in what the user typed.
func marksOf(sent []*letterativ1.Mark) ([]events.Mark, error) {
	var out []events.Mark
	for _, one := range sent {
		mark := events.Mark{Start: int(one.GetStart()), End: int(one.GetEnd())}
		if p := one.GetPlace(); p != nil {
			mark.File = &events.Place{Path: p.GetPath(), Line: int(p.GetLine()), Removed: p.GetRemoved()}
		} else if !one.GetEverybody() {
			id, err := uuid.Parse(one.GetMemberId())
			if err != nil || id == uuid.Nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a mark is of nobody"))
			}
			mark.Member = id
		}
		out = append(out, mark)
	}
	return out, nil
}

func isAgent(list []agents.Agent, person uuid.UUID) bool {
	return slices.ContainsFunc(list, func(a agents.Agent) bool { return a.ID == person })
}

func namedFiles(of []events.NamedFile) []*letterativ1.NamedFile {
	var out []*letterativ1.NamedFile
	for _, f := range of {
		out = append(out, &letterativ1.NamedFile{Name: f.Name, Voice: f.Voice, Sticker: f.Sticker, Emoji: f.Emoji})
	}
	return out
}

func originOf(o *events.Origin) *letterativ1.Origin {
	if o == nil {
		return nil
	}
	by := map[string]letterativ1.Origin_By{events.OriginUser: letterativ1.Origin_BY_USER, events.OriginAgent: letterativ1.Origin_BY_AGENT}[o.By]
	return &letterativ1.Origin{By: by, Name: o.Name, Signature: o.Signature}
}

// replyOf is what a message is a reply to. who has the member who said that.
func replyOf(r *events.Reply, who map[uuid.UUID]dbq.WhoMembersAreRow) *letterativ1.Reply {
	if r == nil {
		return nil
	}
	out := &letterativ1.Reply{EventId: r.Event, Text: r.Text, Files: r.Files, Sticker: sticker(r.Sticker), ForwardedFrom: originOf(r.ForwardedFrom)}
	switch by, known := who[r.By]; {
	case r.System:
		out.By = letterativ1.Reply_BY_LETTERATI
	case known && by.IsUser:
		out.By = letterativ1.Reply_BY_USER
	case known:
		out.By, out.AgentId = letterativ1.Reply_BY_MEMBER, by.Who.String()
	}
	return out
}

func event(e events.Event, agentOf map[uuid.UUID]string, who map[uuid.UUID]dbq.WhoMembersAreRow) (*letterativ1.Event, error) {
	out := &letterativ1.Event{Id: e.ID, At: timestamppb.New(e.At), TimeZone: e.TZ, ConversationId: e.Conversation.String()}
	if !e.ByUser && e.Author != uuid.Nil {
		out.AgentId = e.Author.String()
	}
	if id, ok := strings.CutPrefix(e.RequestID, rooms.UserRequest); ok {
		out.SentId = id
	}
	var err error
	switch e.Kind {
	case events.KindLetter:
		var l events.Letter
		err = e.Decode(&l)
		out.Body = &letterativ1.Event_Letter{Letter: &letterativ1.Letter{To: l.To, Text: l.Text, Sign: l.Sign, Place: l.Place}}
	case events.KindMessage:
		var m events.Message
		err = e.Decode(&m)
		said := &letterativ1.Message{Text: m.Text, ToAll: m.All, Quote: quote(m.Quote), Whisper: m.Whisper, Named: namedFiles(m.Named), Unshown: m.Unshown, ForwardedFrom: originOf(m.ForwardedFrom), ReplyTo: replyOf(m.ReplyTo, who)}
		for _, f := range m.Files {
			said.Files = append(said.Files, file(f))
		}
		for _, f := range m.Emoji {
			said.Emoji = append(said.Emoji, file(f))
		}
		if m.Via != nil {
			said.Via = m.Via.Name
		}
		if m.Topic != nil {
			said.Topic = cmp.Or(m.Topic.Name, m.Topic.ID)
		}
		if turn, ok := strings.CutPrefix(e.RequestID, rooms.TurnRequest); ok {
			said.TurnId = turn
		}
		for _, id := range m.To {
			if agent := agentOf[id]; agent != "" {
				said.To = append(said.To, agent)
			} else {
				said.ToUser = true
			}
		}
		for _, one := range m.Marks {
			mark := &letterativ1.Mark{Start: int32(one.Start), End: int32(one.End), Of: &letterativ1.Mark_Everybody{Everybody: true}} //nolint:gosec // a text is no longer than that
			if one.File != nil {
				mark.Of = &letterativ1.Mark_Place{Place: &letterativ1.Place{Path: one.File.Path, Line: count(one.File.Line), Removed: one.File.Removed}}
			} else if one.Member != uuid.Nil {
				mark.Of = &letterativ1.Mark_MemberId{MemberId: agentOf[one.Member]}
			}
			said.Marks = append(said.Marks, mark)
		}
		out.Body = &letterativ1.Event_Message{Message: said}
	case events.KindDaily:
		var d events.Daily
		err = e.Decode(&d)
		out.Body = &letterativ1.Event_Daily{Daily: timestamppb.New(d.First)}
	case events.KindPass:
		var p events.Pass
		err = e.Decode(&p)
		pass := &letterativ1.Pass{Text: p.Text, ToMain: p.ToMain, Out: p.Out}
		if p.Other != nil {
			pass.Other = &letterativ1.Pass_Room{Id: p.Other.ID.String(), Topic: p.Other.Topic, Private: p.Other.Private, Group: p.Other.Group}
		}
		out.Body = &letterativ1.Event_Pass{Pass: pass}
	case events.KindJoined, events.KindRemoved:
		var m events.Member
		err = e.Decode(&m)
		if who := agentOf[m.Member]; e.Kind == events.KindJoined {
			out.Body = &letterativ1.Event_Joined{Joined: who}
		} else {
			out.Body = &letterativ1.Event_Removed{Removed: who}
		}
	case events.KindNudge:
		var m events.Member
		err = e.Decode(&m)
		out.Body = &letterativ1.Event_Nudged{Nudged: agentOf[m.Member]}
	case events.KindRenamed:
		var r events.Renamed
		err = e.Decode(&r)
		out.Body = &letterativ1.Event_Renamed{Renamed: r.Topic}
	case events.KindNamed:
		var n events.Named
		err = e.Decode(&n)
		out.Body = &letterativ1.Event_Named{Named: &letterativ1.Named{AgentId: n.Agent.String(), From: n.From, To: n.To}}
	case events.KindPaused:
		var p events.Paused
		err = e.Decode(&p)
		out.Body = &letterativ1.Event_Paused{Paused: p.Agent.String()}
	case events.KindResumed:
		var r events.Resumed
		err = e.Decode(&r)
		out.Body = &letterativ1.Event_Resumed{Resumed: r.Agent.String()}
	case events.KindParted:
		var p events.Parted
		err = e.Decode(&p)
		out.Body = &letterativ1.Event_Parted{Parted: p.Agent.String()}
	case events.KindMet:
		var m events.Met
		err = e.Decode(&m)
		out.Body = &letterativ1.Event_Met{Met: m.Agent.String()}
	case events.KindStopped:
		var s events.Stopped
		err = e.Decode(&s)
		if out.Body = (&letterativ1.Event_Stopped{Stopped: true}); s.Blocked {
			out.Body = &letterativ1.Event_Blocked{Blocked: true}
		}
	case events.KindInvited:
		var g events.Invited
		err = e.Decode(&g)
		out.Body = &letterativ1.Event_Invited{Invited: &letterativ1.Invited{GroupId: g.Group.String(), Name: g.Name}}
	case events.KindReplaced:
		var r events.Replaced
		err = e.Decode(&r)
		out.Body = &letterativ1.Event_Replaced{Replaced: &letterativ1.Replaced{
			Model: r.Model, By: r.By, ByProvider: r.ByProvider, Problem: modelProblem(&llm.Error{Kind: llm.ErrorKind(r.Kind), Provider: r.Provider, Name: r.Name}),
		}}
	}
	return out, err
}
