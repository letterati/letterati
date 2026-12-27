package rpcapi

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/favorites"
	"github.com/letterati/letterati/internal/timeline"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type favoriteService struct {
	Options
	kept favorites.Store
}

// favoritesPage is how many favorites are told at once: each is a whole exchange.
const favoritesPage = 20

func (s *favoriteService) SetFavorite(ctx context.Context, req *connect.Request[letterativ1.SetFavoriteRequest]) (*connect.Response[letterativ1.SetFavoriteResponse], error) {
	ids, err := parse(req.Msg.GetConversationId())
	if err != nil {
		return nil, err
	}
	x, err := s.kept.Set(ctx, ids[0], req.Msg.GetEventId(), req.Msg.GetOn())
	if err != nil {
		return nil, favoriteError(err)
	}
	res := &letterativ1.SetFavoriteResponse{}
	for _, e := range x.Said {
		if e.Author == x.Agent {
			res.Said = append(res.Said, e.ID)
		} else {
			res.Heard = append(res.Heard, e.ID)
		}
	}
	return connect.NewResponse(res), nil
}

func (s *favoriteService) ListFavoriteMarks(ctx context.Context, req *connect.Request[letterativ1.ListFavoriteMarksRequest]) (*connect.Response[letterativ1.ListFavoriteMarksResponse], error) {
	ids, err := parse(req.Msg.GetConversationId())
	if err != nil {
		return nil, err
	}
	kept, err := s.kept.In(ctx, ids[0])
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListFavoriteMarksResponse{}
	for _, x := range kept {
		for _, e := range x.Said {
			if e.Author == x.Agent {
				res.EventIds = append(res.EventIds, e.ID)
			}
		}
	}
	return connect.NewResponse(res), nil
}

func (s *favoriteService) CountFavorites(ctx context.Context, req *connect.Request[letterativ1.CountFavoritesRequest]) (*connect.Response[letterativ1.CountFavoritesResponse], error) {
	ids, err := parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, err
	}
	n, err := s.kept.Count(ctx, ids[0])
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&letterativ1.CountFavoritesResponse{Count: count(n)}), nil
}

func (s *favoriteService) ListFavorites(ctx context.Context, req *connect.Request[letterativ1.ListFavoritesRequest]) (*connect.Response[letterativ1.ListFavoritesResponse], error) {
	r, err := s.reader(ctx, req.Msg.GetAgentId(), 0)
	if err != nil {
		return nil, err
	}
	kept, more, err := s.kept.List(ctx, r.agent.ID, cmp.Or(req.Msg.GetBefore(), math.MaxInt64), favoritesPage)
	if err != nil {
		return nil, err
	}
	list, err := s.Agents.List(ctx)
	if err != nil {
		return nil, err
	}
	in, err := r.places(ctx)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListFavoritesResponse{More: more}
	for _, x := range kept {
		one := &letterativ1.Favorite{Id: x.First, ConversationId: x.Conversation.String(), At: timestamppb.New(x.At)}
		if i := slices.IndexFunc(in, func(p *letterativ1.TimelineRoom) bool { return p.GetId() == one.GetConversationId() }); i >= 0 {
			one.Place = in[i]
		}
		if one.Events, err = s.told(ctx, x.Said, list); err != nil {
			return nil, err
		}
		if one.Others, err = r.others(ctx, x); err != nil {
			return nil, err
		}
		res.Favorites = append(res.Favorites, one)
	}
	return connect.NewResponse(res), nil
}

func (s *favoriteService) GetFavoriteSteps(ctx context.Context, req *connect.Request[letterativ1.GetFavoriteStepsRequest]) (*connect.Response[letterativ1.GetFavoriteStepsResponse], error) {
	r, err := s.reader(ctx, req.Msg.GetAgentId(), maxPassage)
	if err != nil {
		return nil, err
	}
	page, err := s.kept.Steps(ctx, r.agent.ID, req.Msg.GetId())
	if err != nil {
		return nil, favoriteError(err)
	}
	res := &letterativ1.GetFavoriteStepsResponse{}
	if res.Entries, res.Wakes, err = r.page(ctx, page); err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// others are those who said some of an exchange and are neither the user nor an agent.
func (r *timelineReader) others(ctx context.Context, x timeline.Exchange) ([]*letterativ1.FavoriteSpeaker, error) {
	var ids []uuid.UUID
	outside := map[uuid.UUID]bool{}
	for _, e := range x.Said {
		if !e.ByUser && e.Author != uuid.Nil && e.Author != x.Agent && !slices.Contains(ids, e.Author) {
			ids = append(ids, e.Author)
			outside[e.Author] = e.ByExternal
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	programs, err := dbq.New(r.Pool).VendorsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	var out []*letterativ1.FavoriteSpeaker
	for _, p := range programs {
		out = append(out, &letterativ1.FavoriteSpeaker{Id: p.ID.String(), Vendor: vendors[p.Vendor]})
	}
	for _, id := range ids {
		if outside[id] {
			name, err := r.by(ctx, x.Conversation, &events.Event{Author: id})
			if err != nil {
				return nil, err
			}
			out = append(out, &letterativ1.FavoriteSpeaker{Id: id.String(), Name: name})
		}
	}
	return out, nil
}

func favoriteError(err error) error {
	if errors.Is(err, favorites.ErrNone) {
		return connect.NewError(connect.CodeNotFound, err)
	}
	return err
}
