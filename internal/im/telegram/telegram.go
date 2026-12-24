// Package telegram is the adapter of internal/im for Telegram: a bot, over the
// Bot API (https://core.telegram.org/bots/api).
//
// The API has a bot's token in its addresses. No error leaves this package with
// it, or with the address, in it (internal/im/wire).
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

// Platform is what Telegram is called in the database.
const Platform = "telegram"

const (
	// pollFor is how long Telegram holds a question for messages that has no
	// answer yet, and patience how long any answer may take beyond that.
	pollFor  = 30 * time.Second
	patience = 20 * time.Second
	// maxAnswer is how many bytes of an answer are read: a hundred messages, with
	// all that Telegram tells of each.
	maxAnswer = 32 << 20
	// maxText is how long the text of a message may be, in UTF-16 units. A rich
	// message may be longer, but one that is refused is sent as plain text.
	maxText = 4096
)

// Telegram speaks with the Bot API.
type Telegram struct {
	api  string
	http *http.Client
}

// New returns an adapter that finds the API at an address. The proxy settings of
// the environment apply.
func New(api string) *Telegram {
	return &Telegram{strings.TrimRight(api, "/"), wire.Client()}
}

// Name is what users call it.
func (t *Telegram) Name() string { return "Telegram" }

// Limits of a message. Telegram has no key for one that is sent again.
func (t *Telegram) Limits() im.Limits { return im.Limits{Text: maxText, Size: units} }

// units is how long Telegram takes a text to be.
func units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// Link is the address that opens a bot in Telegram and hands it a secret, once
// whoever opens it presses the button to start.
func Link(bot, secret string) string {
	return "https://t.me/" + url.PathEscape(bot) + "?start=" + url.QueryEscape(secret)
}

// tokens have the bot's id before the colon.
var tokens = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{10,100}$`)

// Check asks Telegram whose token this is. It returns an *im.Trouble when it is
// nobody's.
func (t *Telegram) Check(ctx context.Context, token string) (im.Bot, error) {
	token = strings.TrimSpace(token)
	var me user
	if err := t.call(ctx, token, "getMe", nil, &me); err != nil {
		return im.Bot{}, trouble(err)
	}
	return im.Bot{
		Platform: Platform, Account: strconv.FormatInt(me.ID, 10), Name: me.name(), Handle: me.Username, Credential: []byte(token),
	}, nil
}

type user struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

func (u user) name() string { return strings.TrimSpace(u.FirstName + " " + u.LastName) }

// refusal is Telegram saying no: it has done nothing of what it was asked.
type refusal struct {
	Code        int    `json:"error_code"`
	Description string `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

func (r *refusal) Error() string { return fmt.Sprintf("telegram: %d %s", r.Code, r.Description) }

// call asks the API one thing. It returns a *refusal when Telegram says no, and
// wire.Unheard when it was not asked; after any other error it may have been.
func (t *Telegram) call(ctx context.Context, token, method string, params, result any) error {
	if !tokens.MatchString(token) {
		return &refusal{Code: http.StatusUnauthorized, Description: "this is not a token"}
	}
	if params == nil {
		params = struct{}{}
	}
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	limit := patience
	if method == "getUpdates" {
		limit += pollFor
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.api+"/bot"+token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return wire.Never(errors.New("telegram: " + method + ": the address of the API is not valid"))
	}
	req.Header.Set("Content-Type", "application/json")
	res, raw, err := wire.Ask(t.http, req, maxAnswer, token)
	if err != nil {
		return fmt.Errorf("telegram: %s: %w", method, err)
	}
	var answer struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		refusal
	}
	if err := json.Unmarshal(raw, &answer); err != nil || !answer.OK && answer.Code == 0 {
		// Something on the way answered instead.
		if res.StatusCode == http.StatusServiceUnavailable || res.StatusCode == http.StatusTooManyRequests {
			return &refusal{Code: res.StatusCode, Description: res.Status}
		}
		return fmt.Errorf("telegram: %s: no answer of the Bot API's: %s", method, res.Status)
	}
	if !answer.OK {
		answer.Description = wire.Hide(answer.Description, token)
		return &answer.refusal
	}
	if err := json.Unmarshal(answer.Result, result); err != nil {
		return fmt.Errorf("telegram: %s: read the answer: %w", method, err)
	}
	return nil
}

// trouble is what an error says about the bot, where it does.
func trouble(err error) error {
	r, ok := errors.AsType[*refusal](err)
	if ok && refused(r) {
		return &im.Trouble{Problem: im.ProblemRefused, Detail: r.Description}
	}
	return err
}

// refused says that Telegram does not know the token: with 401 once it was
// revoked, and with 404 when it never was one.
func refused(r *refusal) bool {
	return r.Code == http.StatusUnauthorized || r.Code == http.StatusNotFound
}
