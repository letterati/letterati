package forward

import (
	"bytes"
	"crypto/rand"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/language"

	"github.com/letterati/letterati/internal/space"
)

// The pages that the core has to show at a link itself, in the language that the
// browser asks for. They are not of Letterati's Web UI, and hold no script.

//go:embed text/*.json page.html
var assets embed.FS

// words are what the pages say, by name; what is in braces is filled in.
type words map[string]struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

var (
	// The first is for whoever asks for none of them.
	languages = []language.Tag{language.English, language.SimplifiedChinese}
	choose    = language.NewMatcher(languages)
	texts     = [...]words{read("en"), read("zh-Hans")}
	shell     = template.Must(template.ParseFS(assets, "page.html"))
)

func read(name string) words {
	raw, err := assets.ReadFile("text/" + name + ".json")
	out := words{}
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err != nil {
		panic(fmt.Errorf("the pages of port forwards in %s: %w", name, err))
	}
	return out
}

// shown is a page.
type shown struct {
	Lang, Nonce, Title, Text string
	// SignIn leads the user to where they sign in, and says so in SignInText.
	SignIn     template.URL
	SignInText string
	Entries    []entry
}

type entry struct {
	Name string
	Link template.URL
}

func tongue(r *http.Request) (words, string) {
	tags, _, _ := language.ParseAcceptLanguage(r.Header.Get("Accept-Language")) // nothing useful is as good as nothing
	_, i, _ := choose.Match(tags...)
	return texts[i], languages[i].String()
}

func fill(text string, about map[string]string) string {
	for name, value := range about {
		text = strings.ReplaceAll(text, "{"+name+"}", value)
	}
	return text
}

func render(p shown) (http.Header, []byte) {
	p.Nonce = rand.Text()
	h := http.Header{}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+p.Nonce+"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "Accept-Language")
	var b bytes.Buffer
	if err := shell.Execute(&b, p); err != nil {
		panic(fmt.Errorf("the page of a port forward: %w", err)) // it only writes to memory
	}
	return h, b.Bytes()
}

// page answers with a page that says what is the matter.
func (s *Service) page(w http.ResponseWriter, r *http.Request, status int, name string, about map[string]string) {
	t, lang := tongue(r)
	p := shown{Lang: lang, Title: t[name].Title, Text: fill(t[name].Text, about)}
	if to := about["sign_in"]; to != "" {
		p.SignIn, p.SignInText = template.URL(to), t["sign_in"].Text //nolint:gosec // a path of the core's own
	}
	header, body := render(p)
	for k, v := range header {
		w.Header()[k] = v
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body) //nolint:gosec // the template has escaped it
	}
}

// listing is the page of a directory. What the daemon says is in there is cleaned: it
// names files right below, and nothing that is hidden.
func listing(r *http.Request, list *space.Listing) (int, http.Header, []byte) {
	t, lang := tongue(r)
	p := shown{Lang: lang, Title: r.URL.Path}
	for _, e := range list.Entries {
		if e.Name == "" || strings.HasPrefix(e.Name, ".") || strings.Contains(e.Name, "/") {
			continue
		}
		one := entry{Name: e.Name, Link: template.URL("./" + url.PathEscape(e.Name))} //nolint:gosec // escaped, and relative
		if !utf8.ValidString(e.Name) {
			one.Name = space.Clean(e.Name)
		}
		if e.Dir {
			one.Name, one.Link = one.Name+"/", one.Link+"/"
		}
		p.Entries = append(p.Entries, one)
	}
	switch {
	case r.Method == http.MethodHead: // nobody has looked
	case len(p.Entries) == 0:
		p.Text = t["empty"].Text
	case list.More:
		p.Text = fill(t["more"].Text, map[string]string{"count": fmt.Sprint(len(p.Entries))})
	}
	h, body := render(p)
	if r.Method == http.MethodHead {
		body = nil
	}
	return http.StatusOK, h, body
}
