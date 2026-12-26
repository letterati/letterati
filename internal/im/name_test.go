package im_test

import (
	"slices"
	"testing"
	"time"

	"github.com/letterati/letterati/internal/im"
)

// A bot is called as its agent is from when it is connected, and changes its name
// with the agent.
func TestABotIsCalledAsItsAgent(t *testing.T) {
	w := newWorld(t)
	w.carrier.Renames = true
	w.connect(w.ada, "carrier", "c1", nil)
	is := func(name string, misnamed bool, detail string) func() bool {
		return func() bool {
			a := w.of(w.ada, "carrier")
			return a.Name == name && a.Misnamed == misnamed && a.NameDetail == detail
		}
	}
	call := func(name string) {
		w.exec("UPDATE persons SET name = $2 WHERE id = $1", w.ada, name)
		w.Bell.Ring()
	}
	w.until("it is called as she is", is("Ada", false, ""))
	call("Ava")
	w.until("it is called as she is now", is("Ava", false, ""))

	// What the platform does not take is said, and asked again after a while.
	w.carrier.RefuseNames("It is\ntoo short")
	call("A")
	w.until("it keeps the one before", is("Ava", true, "It is too short"))
	w.carrier.RefuseNames("")
	w.passes(10*time.Minute, "it is asked again", is("A", false, ""))

	// Called as before, there is nothing to tell the platform.
	w.carrier.RefuseNames("No")
	call("Eve")
	w.until("it is refused", is("A", true, "No"))
	call("A")
	w.until("all is as it was", is("A", false, ""))
	if got := w.carrier.Names("c1"); !slices.Equal(got, []string{"Ada", "Ava", "A"}) {
		t.Errorf("it was called %q", got)
	}

	// Another bot has its name anew, and so has one whose credential is changed.
	call("Eve")
	w.until("it is refused", is("A", true, "No"))
	w.carrier.RefuseNames("")
	w.must(w.Connect(t.Context(), w.ada, bot("carrier", "c1", "another secret"), nil))
	w.until("it is asked at once", is("Eve", false, ""))
	w.must(w.Connect(t.Context(), w.ada, bot("carrier", "c2", "secret"), nil))
	w.until("the other as well", func() bool { return slices.Equal(w.carrier.Names("c2"), []string{"Eve"}) })
	w.until("it is known", is("Eve", false, ""))
	w.must(w.Connect(t.Context(), w.bea, im.Bot{Platform: "carrier", Account: "c3", Name: "Bea", Credential: []byte("s")}, nil))
	w.until("she has one", func() bool { return len(w.carrier.Used("c3")) > 0 })
	if got := w.carrier.Names("c3"); len(got) != 0 {
		t.Errorf("one that is called so already was renamed: %q", got)
	}
}
