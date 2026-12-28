package driver

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// answers is a script that runs a program and prints its answers to what it is asked
// on its input, each with an id that begins with "look-", until there are that many.
// Such a program ends as soon as its input does, whatever it was asked, so that is
// kept open until then.
func answers(program string, many int) string {
	return `d=$(mktemp -d) && mkfifo "$d/in" || exit 1
exec 4<&0
` + program + ` <"$d/in" 2>/dev/null | {
	exec 3>"$d/in"
	cat <&4 >&3
	n=0
	while [ $n -lt ` + strconv.Itoa(many) + ` ] && IFS= read -r line; do
		case $line in *'id":"look-'*) n=$((n+1)); printf '%s\n' "$line";; esac
	done
}
rm -rf "$d"`
}

// jsonIn reads the one JSON object among what a command printed.
func jsonIn(out string, v any) bool {
	from, to := strings.Index(out, "{"), strings.LastIndex(out, "}")
	return from >= 0 && to > from && json.Unmarshal([]byte(out[from:to+1]), v) == nil
}

// moment is a time as vendors write it, or zero.
func moment(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

var reasons = []struct {
	words  *regexp.Regexp
	reason Reason
}{
	// Codex says "rate limits" whatever went wrong with asking for them.
	{regexp.MustCompile(`(?i)\b429\b|too many requests|rate.?limit(ed|.?(exceeded|reached|error))`), ReasonTooOften},
	{regexp.MustCompile(`(?i)\b401\b|unauthori[sz]ed|unauthenticated|not (logged|signed) in|login required`), ReasonSignedOut},
	{regexp.MustCompile(`(?i)\b403\b|forbidden`), ReasonNotAllowed},
	{regexp.MustCompile(`(?i)time[d_ ]*out|deadline exceeded`), ReasonLate},
	{regexp.MustCompile(`(?i)connection refused|no such host|network|error sending request|fetch failed|\bdial\b|\beof\b`), ReasonNetwork},
}

// reasonIn is what kind of failure somebody speaks of.
func reasonIn(words string) Reason {
	for _, r := range reasons {
		if r.words.MatchString(words) {
			return r.reason
		}
	}
	return ReasonOther
}

// count adds a window of the quota. One of which the vendor does not say how much is
// used is left out: it is not known, which is not the same as unused.
func (a *Account) count(group string, minutes int, used *float64, resets time.Time) {
	if used != nil {
		a.Windows = append(a.Windows, Window{Group: group, Minutes: minutes, Used: *used, Resets: resets})
	}
}

// counted ends the reading of a quota, with why there was no answer, if there was
// none.
func (a Account) counted(why Reason) Account {
	if len(a.Windows) == 0 {
		if a.Unknown = why; why == "" {
			a.Unknown = ReasonOther
		}
	}
	return a
}
