// Package rpcapi serves the Web UI's Connect API. It is the only package that
// knows the generated types.
package rpcapi

import (
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/letterati/letterati/internal/agents"
	"github.com/letterati/letterati/internal/auth"
	"github.com/letterati/letterati/internal/bell"
	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/codingagent"
	"github.com/letterati/letterati/internal/favorites"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/forward"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/lark"
	"github.com/letterati/letterati/internal/im/telegram"
	"github.com/letterati/letterati/internal/live"
	"github.com/letterati/letterati/internal/models"
	"github.com/letterati/letterati/internal/notices"
	"github.com/letterati/letterati/internal/presence"
	"github.com/letterati/letterati/internal/push"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/secrets"
	"github.com/letterati/letterati/internal/skills"
	"github.com/letterati/letterati/internal/space"
	"github.com/letterati/letterati/internal/speech"
	"github.com/letterati/letterati/internal/voices"
	"github.com/letterati/letterati/internal/wake"
	"github.com/letterati/letterati/rpc/letterati/v1/letterativ1connect"
)

// Prefix is the path every service is served under.
const Prefix = "/rpc"

// maxRequest is far above any call's size. Anyone can try to log in, so that must
// not read without end.
const maxRequest = 1 << 20

// Options is what the API needs.
type Options struct {
	Auth   *auth.Service
	Models *models.Service
	Clock  clock.Clock
	Log    *slog.Logger
	Pool   *pgxpool.Pool
	Agents *agents.Store
	Rooms  *rooms.Store
	Coding *codingagent.Host
	Runner *wake.Runner
	Spaces *space.Manager
	// Forwards are the links to what is in the Spaces.
	Forwards *forward.Service
	Files    *files.Store
	Skills   *skills.Store
	IM       *im.Service
	Speech   *speech.Service
	Voices   *voices.Service
	// Telegram checks the bots that are to be connected.
	Telegram *telegram.Telegram
	// Lark are the codes that are scanned to make a bot there.
	Lark *lark.Scans
	// Presence is told by the pages whether the user is there.
	Presence *presence.Service
	// Push has the user's browsers tell of what agents say.
	Push *push.Service
	// Notices are what went wrong.
	Notices *notices.Box
	// Secrets takes what the user enters to where it goes.
	Secrets *secrets.Service
	// Bell rings when there is something new for the pages that watch.
	Bell *bell.Bell
	// Live holds ephemeral streaming text pushed over Watch without querying the database.
	Live *live.Hub
	// CookieName is the session cookie's. Cookies ignore ports, so two
	// cores on one machine must not share a name.
	CookieName string
	// PublicURL is where the user's browser finds the Web UI; empty when nobody said.
	// Passkeys and notifications work there alone.
	PublicURL string
	// Port is the core's own. ChatGPT sends the browser there.
	Port    int
	Version string
	// Migration is the last one the database has.
	Migration int64
	StartedAt time.Time
}

// Handler serves every service under Prefix. Every call but those to log in needs
// a session.
func Handler(o Options) http.Handler {
	with := connect.WithHandlerOptions(connect.WithReadMaxBytes(maxRequest), connect.WithInterceptors(plainErrors{o.Log}))
	mux := http.NewServeMux()
	mux.Handle(letterativ1connect.NewAgentServiceHandler(&agentService{o}, with))
	mux.Handle(letterativ1connect.NewAvatarServiceHandler(&avatarService{o}, with))
	mux.Handle(letterativ1connect.NewContactServiceHandler(&contactService{o}, with))
	mux.Handle(letterativ1connect.NewContextServiceHandler(&contextService{o}, with))
	mux.Handle(letterativ1connect.NewConversationServiceHandler(&conversationService{o}, with))
	mux.Handle(letterativ1connect.NewAuthServiceHandler(&login{o}, with))
	mux.Handle(letterativ1connect.NewCodingAgentServiceHandler(&codingAgentService{o}, with))
	mux.Handle(letterativ1connect.NewFavoriteServiceHandler(&favoriteService{o, favorites.Store{Pool: o.Pool, Clock: o.Clock}}, with))
	mux.Handle(letterativ1connect.NewForwardServiceHandler(&forwardService{o}, with))
	mux.Handle(letterativ1connect.NewGroupServiceHandler(&groupService{o}, with))
	mux.Handle(letterativ1connect.NewIMServiceHandler(&imService{o}, with))
	mux.Handle(letterativ1connect.NewCallServiceHandler(&callService{o}, with))
	mux.Handle(letterativ1connect.NewMemoryServiceHandler(&memoryService{o}, with))
	mux.Handle(letterativ1connect.NewSkillServiceHandler(&skillService{o}, with))
	mux.Handle(letterativ1connect.NewDriveServiceHandler(&driveService{o}, with))
	mux.Handle(letterativ1connect.NewNoticeServiceHandler(&noticeService{o}, with))
	mux.Handle(letterativ1connect.NewNotificationServiceHandler(&notificationService{o}, with))
	mux.Handle(letterativ1connect.NewReminderServiceHandler(&reminderService{o}, with))
	mux.Handle(letterativ1connect.NewModelServiceHandler(&modelService{o}, with))
	mux.Handle(letterativ1connect.NewPasskeyServiceHandler(&passkeyService{o}, with))
	mux.Handle(letterativ1connect.NewProfileServiceHandler(&profileService{o}, with))
	mux.Handle(letterativ1connect.NewRoomServiceHandler(&roomService{o}, with))
	mux.Handle(letterativ1connect.NewSecretServiceHandler(&secretService{o}, with))
	mux.Handle(letterativ1connect.NewSpaceServiceHandler(&spaceService{o}, with))
	mux.Handle(letterativ1connect.NewStatusServiceHandler(&statusService{o}, with))
	mux.Handle(letterativ1connect.NewStickerServiceHandler(&stickerService{o}, with))
	mux.Handle(letterativ1connect.NewSystemServiceHandler(&system{o}, with))
	mux.Handle(letterativ1connect.NewTerminalServiceHandler(&terminalService{o}, with))
	mux.Handle(letterativ1connect.NewVoiceServiceHandler(&voiceService{o}, with))
	mux.Handle(letterativ1connect.NewWorkplaceServiceHandler(&workplaceService{o}, with))
	mux.Handle(letterativ1connect.NewTimelineServiceHandler(&timelineService{o}, with))
	return http.StripPrefix(Prefix, &guard{Options: o, next: mux, errors: connect.NewErrorWriter()})
}
