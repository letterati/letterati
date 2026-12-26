package lark

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"

	"github.com/letterati/letterati/internal/im"
)

// reviewed says that somebody in the user's organisation has yet to decide on an
// earlier change of the app: until then there can be no other.
var reviewed = []int{210010, 210302}

// Rename changes the name in the app's settings and publishes these, without which
// nobody sees it. In an organisation that reviews its apps it takes until somebody
// there has allowed it.
//
// Lark's documents say that this is only for apps made in its developer console. For
// others the answer says so, and the user can still change the name there themselves.
//
// Lark, as opposed to Feishu, has nothing for this at all: its API answers that there is
// no such page.
//
// The name is set in Chinese alone: an app has other languages only if somebody has added
// them, and those are theirs.
func (l *Lark) Rename(ctx context.Context, c im.Connection, name string) im.Answer {
	a, err := l.app(c)
	if err != nil {
		return im.Answer{Outcome: im.NotNow}
	}
	is, err := l.stands(ctx, a)
	if err != nil {
		// It cannot be used now, which the user is told as such.
		return im.Answer{Outcome: im.NotNow}
	}
	if is == name {
		return im.Answer{Outcome: im.Sent}
	}
	if a.Brand == larks {
		return im.Answer{Outcome: im.Refused}
	}
	const why = "机器人改名"
	at := "/open-apis/application/v7/applications/" + url.PathEscape(a.id)
	var done struct{}
	err = l.call(ctx, a, http.MethodPatch, at+"/base", nil, map[string]any{"i18ns": []map[string]string{{"i18n_key": "zh_cn", "name": name}}}, &done)
	if err == nil {
		err = l.call(ctx, a, http.MethodPost, at+"/publish", nil, map[string]string{"mobile_default_ability": "bot", "pc_default_ability": "bot", "remark": why, "changelog": why}, &done)
	}
	if err == nil {
		return im.Answer{Outcome: im.Sent}
	}
	if r, ok := errors.AsType[*refusal](err); ok && slices.Contains(reviewed, r.Code) {
		return im.Answer{Outcome: im.NotNow, Detail: r.detail()}
	}
	return failed(err)
}
