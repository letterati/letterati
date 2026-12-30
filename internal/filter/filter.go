// Package filter runs what an agent wrote to say which of the things it listens for wake
// it: a function in JavaScript, which is given one of them and returns whether it does. It
// reaches no file, no network and nothing else of Letterati, keeps nothing from one thing
// to the next, and is stopped when it takes too long or too much memory.
package filter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
)

const (
	// Within is how long a filter may take for all that it is given at once. What it holds
	// up meanwhile is the whole installation.
	Within = time.Second
	// maxMemory is how much it may have for each, in bytes.
	maxMemory = 16 << 20
)

// around is what stands around a filter. What it reads and there is none of is a mistake,
// which would otherwise be found by nobody: the filter would just never return true. So is
// one that returns nothing.
const around = `const written = (
%s
);
const strict = (name, it) => new Proxy(it, {
  get(it, key) {
    if (typeof key === "symbol" || key in it || key === "toJSON") return it[key];
    throw new TypeError(name + " has no " + key + ", but " + Object.keys(it).join(", "));
  },
});
export function wakes(e) {
  if (typeof written !== "function") throw new TypeError("it is no function");
  if (e.files) e.files = e.files.map((file) => strict("a file", file));
  const is = written(strict("e", e));
  if (is === undefined) throw new TypeError("it returned nothing, and not true or false");
  if (typeof is?.then === "function") throw new TypeError("it must not be async");
  return !!is;
}`

// Run gives each of the events to a filter by itself, and says which of them it lets
// through. zone is the one that dates are in there. problem is what is wrong with the
// filter, in words for whoever wrote it, and empty when nothing is.
func Run(ctx context.Context, written string, zone *time.Location, all []map[string]any) (through []bool, problem string) {
	defer func() {
		if recover() != nil { // it is another's program, and runs what anybody may have written
			through, problem = nil, "it cannot be run"
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, Within)
	defer cancel()
	source := fmt.Sprintf(around, strings.TrimRight(written, "; \t\r\n"))
	module, err := moejs.CompileWith("filter", source, moejs.CompileOptions{Context: ctx})
	if err != nil {
		return nil, wrong(err)
	}
	hook, err := module.Hook("wakes")
	if err != nil {
		return nil, wrong(err)
	}
	for _, one := range all {
		event, err := json.Marshal(one)
		if err != nil {
			return nil, wrong(err)
		}
		// Each has a runtime of its own, so that what one leaves behind changes nothing for
		// the next: it would be gone anyway once Letterati starts again.
		rt := moejs.NewRuntime(moejs.Options{TimeZone: zone, DisableDynamicCode: true, MemoryLimit: maxMemory})
		var is any
		if err := rt.RunContext(ctx, func(rt *moejs.Runtime) error {
			if err := rt.Load(module); err != nil {
				return err
			}
			e, err := rt.ParseJSON(event)
			if err != nil {
				return err
			}
			v, err := rt.Call(hook, e)
			if err != nil {
				return err
			}
			is, err = rt.ToGo(v)
			return err
		}); err != nil {
			return nil, wrong(err)
		}
		through = append(through, is == true)
	}
	return through, ""
}

// wrong is an error in words for whoever wrote the filter.
func wrong(err error) string {
	var syntax *moejs.SyntaxError
	var thrown *moejs.Exception
	var stopped *moejs.InterruptedError
	switch {
	case errors.As(err, &syntax):
		return fmt.Sprintf("SyntaxError: %s, in line %d", syntax.Message, max(1, syntax.Line-1)) // it begins in the second
	case errors.Is(err, moejs.ErrMemoryLimit):
		return "it takes too much memory"
	case errors.As(err, &stopped), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "it takes too long"
	case errors.As(err, &thrown):
		if name := thrown.Name(); name != "" {
			return name + ": " + thrown.Message()
		}
		return "it threw " + thrown.Message()
	}
	return "it cannot be run"
}
