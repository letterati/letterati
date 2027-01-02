package secrets

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

// What a command prints goes to a model, so a secret must not be in it, in none of the ways in
// which programs commonly write one.
func TestMask(t *testing.T) {
	value := "s3cret \"pass\"/word+1?é\nsecond-line-of-it\n"
	line := strings.TrimSpace(strings.Split(value, "\n")[0])
	inJSON, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{
		"as it is": "got " + value + ".", "a line": "line 2: second-line-of-it.", "JSON": string(inJSON),
		"a query": "https://example.com/?key=" + url.QueryEscape(line) + "&b=1", "a path": "https://example.com/" + url.PathEscape(line),
		"Base64":            "Basic " + base64.StdEncoding.EncodeToString([]byte(line)),
		"Base64 behind one": "Basic " + base64.StdEncoding.EncodeToString([]byte("a:"+line)),
		"Base64 behind two": "Basic " + base64.StdEncoding.EncodeToString([]byte("ab:"+line)),
		"Base64 in a URL":   base64.RawURLEncoding.EncodeToString([]byte("abc:" + line)),
	} {
		got, _ := mask([]byte(out), forms([]byte(value)), false)
		// At most two characters at either edge of it in Base64 stay, which say less than one of it.
		if !strings.Contains(got, masked) || strings.Contains(got, "s3cret") || strings.Contains(got, "second") || len(got) > len(out)-len(line)+20 {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// The user enters it because of what they read, so there is nothing that they cannot see.
func TestHides(t *testing.T) {
	for s, want := range map[string]bool{
		"gpg --sign\n\tфайл 文件 👩\u200d💻": false, "echo a\rb": true, "cat \u202egpj.sh": true, "ls\u200b": true, "\x1b[2K": true,
	} {
		a := Asked{Secrets: []Wanted{{Name: "Key"}}, Command: s}
		if got := a.Clean() == "secret_hides"; got != want {
			t.Errorf("%q: %v", s, got)
		}
	}
}
