package rpcapi

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/spacetools"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

type skillService struct{ Options }

var skillProblems = map[string]letterativ1.ListSkillsResponse_Problem{
	"":                    letterativ1.ListSkillsResponse_PROBLEM_UNSPECIFIED,
	skills.ProblemAway:    letterativ1.ListSkillsResponse_PROBLEM_AWAY,
	skills.ProblemLate:    letterativ1.ListSkillsResponse_PROBLEM_LATE,
	skills.ProblemStorage: letterativ1.ListSkillsResponse_PROBLEM_STORAGE,
	skills.ProblemMachine: letterativ1.ListSkillsResponse_PROBLEM_MACHINE,
	skills.ProblemFailed:  letterativ1.ListSkillsResponse_PROBLEM_FAILED,
}

var skillReasons = map[string]letterativ1.RefusedSkill_Reason{
	skills.WhyName:        letterativ1.RefusedSkill_REASON_NAME,
	skills.WhyLink:        letterativ1.RefusedSkill_REASON_LINK,
	skills.WhyNoManifest:  letterativ1.RefusedSkill_REASON_NO_MANIFEST,
	skills.WhyFront:       letterativ1.RefusedSkill_REASON_FRONT,
	skills.WhyOtherName:   letterativ1.RefusedSkill_REASON_OTHER_NAME,
	skills.WhyUndescribed: letterativ1.RefusedSkill_REASON_UNDESCRIBED,
	skills.WhyLong:        letterativ1.RefusedSkill_REASON_LONG,
	skills.WhyMany:        letterativ1.RefusedSkill_REASON_MANY,
	skills.WhyBig:         letterativ1.RefusedSkill_REASON_BIG,
	skills.WhyUnreadable:  letterativ1.RefusedSkill_REASON_UNREADABLE,
	skills.WhyFull:        letterativ1.RefusedSkill_REASON_FULL,
	skills.WhyNotPutBack:  letterativ1.RefusedSkill_REASON_NOT_PUT_BACK,
}

func (s *skillService) ListSkills(ctx context.Context, req *connect.Request[letterativ1.ListSkillsRequest]) (*connect.Response[letterativ1.ListSkillsResponse], error) {
	agent, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := s.Skills.All(ctx, agent)
	if err != nil {
		return nil, err
	}
	has, err := s.Spaces.As(agent).Spaces(ctx)
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListSkillsResponse{
		Problem: skillProblems[all.Problem], TriedAt: stamp(all.Tried), DoneAt: stamp(all.Done), HasHome: spacetools.HasHome(has),
		MaxDescription: skills.MaxDescription, MaxBytes: skills.MaxBytes, MaxEntries: skills.MaxEntries, MaxSkills: skills.MaxSkills,
	}
	for _, v := range all.Skills {
		if v.Deleted {
			res.Gone = append(res.Gone, skill(v))
		} else {
			res.Skills = append(res.Skills, skill(v))
		}
	}
	for _, r := range all.Refused {
		res.Refused = append(res.Refused, &letterativ1.RefusedSkill{Name: r.Name, Reason: skillReasons[r.Why], Detail: r.Detail, Since: timestamppb.New(r.Since)})
	}
	return connect.NewResponse(res), nil
}

func (s *skillService) ListSkillVersions(ctx context.Context, req *connect.Request[letterativ1.ListSkillVersionsRequest]) (*connect.Response[letterativ1.ListSkillVersionsResponse], error) {
	agent, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	all, err := s.Skills.Versions(ctx, agent, req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	res := &letterativ1.ListSkillVersionsResponse{}
	for _, v := range all {
		one := &letterativ1.SkillVersion{Skill: skill(v)}
		for _, f := range v.Changes {
			kind := letterativ1.SkillFileChange_KIND_CHANGED
			if !f.Was {
				kind = letterativ1.SkillFileChange_KIND_ADDED
			} else if !f.Is {
				kind = letterativ1.SkillFileChange_KIND_REMOVED
			}
			one.Files = append(one.Files, &letterativ1.SkillFileChange{Path: f.Path, Kind: kind})
		}
		res.Versions = append(res.Versions, one)
	}
	return connect.NewResponse(res), nil
}

func (s *skillService) GetSkillVersion(ctx context.Context, req *connect.Request[letterativ1.GetSkillVersionRequest]) (*connect.Response[letterativ1.GetSkillVersionResponse], error) {
	agent, err := uuid.Parse(req.Msg.GetAgentId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	c, err := s.Skills.Content(ctx, agent, req.Msg.GetName(), req.Msg.GetVersion())
	var was skills.Content
	if err == nil {
		// The first has none before it, and one that came back after it was deleted has an
		// empty one.
		was, err = s.Skills.Content(ctx, agent, req.Msg.GetName(), req.Msg.GetVersion()-1)
		if errors.Is(err, files.ErrNone) {
			err = nil
		}
	}
	switch {
	case errors.Is(err, files.ErrNone):
		return nil, connect.NewError(connect.CodeNotFound, files.ErrNone)
	case errors.Is(err, files.ErrStorage) && ctx.Err() == nil:
		s.Log.Error("the file storage does not work", "err", err)
		return nil, connect.NewError(connect.CodeUnavailable, files.ErrStorage)
	case err != nil:
		return nil, err
	}
	res := &letterativ1.GetSkillVersionResponse{Text: c.Text, Truncated: c.Cut, Changes: pieces(was.Text, c.Text)}
	for _, f := range c.Files {
		res.Files = append(res.Files, &letterativ1.SkillFile{Path: f.Path, Size: f.Size, FileId: f.ID.String()})
	}
	return connect.NewResponse(res), nil
}

func skill(v skills.Version) *letterativ1.Skill {
	return &letterativ1.Skill{Name: v.Name, Version: int32(v.Version), Description: v.Description, Deleted: v.Deleted, At: timestamppb.New(v.At)} //nolint:gosec // stored in 32 bits
}

func stamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}
