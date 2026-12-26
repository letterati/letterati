package notices

import (
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/letterati/letterati/internal/llm"
)

// Of is what may be shown of an error: what kind it is, codes and ids, and where in the
// program a panic was. What it says itself is left out, all of it: there may be what
// somebody wrote in it, a command, a file's name, a key, or an address with a token. The
// log has it.
func Of(err error) Details {
	var d Details
	if e, ok := errors.AsType[*llm.Error](err); ok {
		return Details{Error: string(e.Kind), Provider: e.Provider, Name: e.Name, Status: e.Status, Code: word(e.Code), Request: word(e.RequestID)}
	}
	if e, ok := errors.AsType[*pgconn.PgError](err); ok {
		d.Code = word(e.Code)
	}
	if e, ok := errors.AsType[*Panic](err); ok {
		d.Error, d.Trace = "panic: "+fmt.Sprintf("%T", e.value), e.trace
		return d
	}
	d.Error = strings.Join(kinds(err), ", ")
	if d.Error == "" {
		d.Error = "internal"
	}
	return d
}

// plain is what a code or an id looks like. Whoever sends anything else as one may have
// put words there.
var plain = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,99}$`)

func word(s string) string {
	if !plain.MatchString(s) {
		return ""
	}
	return s
}

// kinds are the types of an error and of those it came of, but for those that every
// error may have.
func kinds(err error) (out []string) {
	switch e := err.(type) { //nolint:errorlint // it goes through all of them itself
	case nil:
		return nil
	case syscall.Errno:
		return []string{e.Error()} // one of a fixed list
	case interface{ Unwrap() []error }:
		for _, one := range e.Unwrap() {
			for _, k := range kinds(one) {
				if !slices.Contains(out, k) {
					out = append(out, k)
				}
			}
		}
		return out
	}
	if name := strings.TrimPrefix(fmt.Sprintf("%T", err), "*"); name != "errors.errorString" && name != "fmt.wrapError" && !strings.HasPrefix(name, "wake.") {
		out = []string{name}
	}
	return append(out, kinds(errors.Unwrap(err))...)
}

// maxTrace is how many places of a panic are kept.
const maxTrace = 8

// here is how the names of this program's own functions begin.
const here = "github.com/letterati/letterati/"

// Panic is one that was recovered from.
type Panic struct {
	value any
	trace []string
	stack []byte
}

// Recovered is to be called by the function that recovers.
func Recovered(value any) *Panic {
	p := &Panic{value: value, stack: debug.Stack()}
	at := make([]uintptr, 64)
	frames := runtime.CallersFrames(at[:runtime.Callers(1, at)])
	// What comes before that recovers.
	for began := false; len(p.trace) < maxTrace; {
		f, more := frames.Next()
		if name, own := strings.CutPrefix(f.Function, here); began && own {
			p.trace = append(p.trace, fmt.Sprintf("%s (%s:%d)", name, f.File[strings.LastIndex(f.File, "/")+1:], f.Line))
		}
		began = began || f.Function == "runtime.gopanic"
		if !more {
			break
		}
	}
	return p
}

func (p *Panic) Error() string { return fmt.Sprintf("panic: %v\n%s", p.value, p.stack) }
