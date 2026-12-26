package lark

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"

	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/im/wire"
)

// reviewed says that somebody in the user's organisation has yet to decide on an
// earlier change of the app: until then there can be no other.
var reviewed = []int{210010, 210302}

// Rename changes the name in the app's settings.
//
// The name is set in Chinese alone: an app has other languages only if somebody has added
// them, and those are theirs.
func (l *Lark) Rename(ctx context.Context, c im.Connection, name string) im.Answer {
	return l.publish(ctx, c, "机器人改名", func(called string) bool { return called == name }, func(*app) (any, error) {
		return map[string]any{"i18ns": []map[string]string{{"i18n_key": "zh_cn", "name": name}}}, nil
	})
}

// SetAvatar changes the picture in the app's settings. They have only the address of one
// that was handed in before.
func (l *Lark) SetAvatar(ctx context.Context, c im.Connection, f im.Upload) im.Answer {
	return l.publish(ctx, c, "机器人更换头像", func(string) bool { return false }, func(a *app) (any, error) {
		var put struct {
			Data struct {
				URL string `json:"url"`
			} `json:"data"`
		}
		form := wire.Form{File: "avatar", Name: f.Name, Size: f.Size, Open: f.Open}
		err := l.call(ctx, a, http.MethodPost, "/open-apis/application/v7/app_avatar/upload", nil, form, &put)
		if err == nil && put.Data.URL == "" {
			err = errors.New("lark: no address of the avatar came")
		}
		return map[string]string{"avatar_url": put.Data.URL}, err
	})
}

// publish changes the app's settings and publishes these, without which nobody sees it.
// In an organisation that reviews its apps it takes until somebody there has allowed it.
// is says, from what the app is called, whether all is as it is to be already, and
// change what else to write into the settings.
//
// Lark's documents say that this is only for apps made in its developer console. For
// others the answer says so, and the user can still change it there themselves.
//
// Lark, as opposed to Feishu, has nothing for this at all: its API answers that there is
// no such page.
func (l *Lark) publish(ctx context.Context, c im.Connection, why string, is func(called string) bool, change func(*app) (any, error)) im.Answer {
	a, err := l.app(c)
	if err != nil {
		return im.Answer{Outcome: im.NotNow}
	}
	// Whoever publishes does so with all that was changed until then, and a second time
	// there may be nothing left to publish.
	a.publishing.Lock()
	defer a.publishing.Unlock()
	called, err := l.stands(ctx, a)
	if err != nil {
		// It cannot be used now, which the user is told as such.
		return im.Answer{Outcome: im.NotNow}
	}
	if is(called) {
		return im.Answer{Outcome: im.Sent}
	}
	if a.Brand == larks {
		return im.Answer{Outcome: im.Refused}
	}
	at := "/open-apis/application/v7/applications/" + url.PathEscape(a.id)
	var done struct{}
	what, err := change(a)
	if err == nil {
		err = l.call(ctx, a, http.MethodPatch, at+"/base", nil, what, &done)
	}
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
