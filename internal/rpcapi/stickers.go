package rpcapi

import (
	"context"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/stickers"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type stickerService struct{ Options }

var stickerFormats = map[string]letterativ1.Sticker_Format{
	events.StickerStatic:   letterativ1.Sticker_FORMAT_STATIC,
	events.StickerAnimated: letterativ1.Sticker_FORMAT_ANIMATED,
	events.StickerVideo:    letterativ1.Sticker_FORMAT_VIDEO,
}

// sticker is what a file is as one; nil for any other.
func sticker(s *events.Sticker) *letterativ1.Sticker {
	if s == nil {
		return nil
	}
	return &letterativ1.Sticker{Format: stickerFormats[s.Format], Emoji: s.Emoji, EmojiId: s.EmojiID, Name: s.Name}
}

var stickerChanges = map[string]letterativ1.StickerChange_Kind{
	stickers.Added:     letterativ1.StickerChange_KIND_ADDED,
	stickers.Renamed:   letterativ1.StickerChange_KIND_RENAMED,
	stickers.Noted:     letterativ1.StickerChange_KIND_NOTED,
	stickers.Favored:   letterativ1.StickerChange_KIND_FAVORED,
	stickers.Unfavored: letterativ1.StickerChange_KIND_UNFAVORED,
	stickers.Deleted:   letterativ1.StickerChange_KIND_DELETED,
}

func (s *stickerService) ListStickers(ctx context.Context, req *connect.Request[letterativ1.ListStickersRequest]) (*connect.Response[letterativ1.ListStickersResponse], error) {
	agent, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := stickers.Ever(ctx, s.Pool, agent)
	if err != nil {
		return nil, err
	}
	used, err := stickers.Used(ctx, s.Pool, agent)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListStickersResponse{}
	for _, i := range all {
		one := s.collected(i)
		if u, sent := used[i.ID]; sent {
			one.Sent, one.LastSentAt, one.LastConversationId, one.LastEventId = count(int(u.Times)), timestamppb.New(u.At), u.Conversation.String(), u.Event
		}
		res.Stickers = append(res.Stickers, one)
	}
	return connect.NewResponse(res), nil
}

func (s *stickerService) ListStickerChanges(ctx context.Context, req *connect.Request[letterativ1.ListStickerChangesRequest]) (*connect.Response[letterativ1.ListStickerChangesResponse], error) {
	id, err := uuid.Parse(req.Msg.GetId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := stickers.History(ctx, s.Pool, id)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListStickerChangesResponse{}
	for _, c := range all {
		res.Changes = append(res.Changes, &letterativ1.StickerChange{Kind: stickerChanges[c.What], Name: c.Name, Note: c.Note, Favorite: c.Favorite, At: timestamppb.New(c.At), Step: c.Step})
	}
	return connect.NewResponse(res), nil
}

func (s *stickerService) ListEmojiFor(ctx context.Context, req *connect.Request[letterativ1.ListEmojiForRequest]) (*connect.Response[letterativ1.ListEmojiForResponse], error) {
	conversation, err := uuid.Parse(req.Msg.GetConversationId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := stickers.EmojiIn(ctx, s.Pool, conversation)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListEmojiForResponse{}
	for _, i := range all {
		res.Emoji = append(res.Emoji, s.collected(i))
	}
	return connect.NewResponse(res), nil
}

func (s *stickerService) collected(i stickers.Item) *letterativ1.CollectedSticker {
	out := &letterativ1.CollectedSticker{Id: i.ID.String(), File: file(i.File), Name: i.Name, Note: i.Note, Favorite: i.Favorite, Set: i.File.Sticker.Set, CollectedAt: timestamppb.New(i.At)}
	if platform := i.File.Sticker.Platform; platform != "" {
		out.Platform = s.IM.PlatformName(platform)
	}
	if i.Deleted != nil {
		out.DeletedAt = timestamppb.New(*i.Deleted)
	}
	return out
}
