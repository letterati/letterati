package im_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A bot is given its agent's avatar, once. What the platform does not take is said and
// asked again, and a bot whose agent has none is left as it is.
func TestABotHasTheAvatarOfItsAgent(t *testing.T) {
	w := newWorld(t)
	w.carrier.Pictures = true
	w.connect(w.ada, "carrier", "c1", nil)
	version := 0
	change := func(content string) uuid.UUID {
		id := w.file("avatar.jpg", content).ID
		version++
		w.exec("UPDATE files SET state = 'kept' WHERE id = $1", id)
		w.exec("INSERT INTO avatars (person_id, version, file_id, by_self, created_at) VALUES ($1, $2, $3, false, now())", w.ada, version, id)
		w.Bell.Ring()
		return id
	}
	is := func(given uuid.UUID, behind bool, detail string) func() bool {
		return func() bool {
			a := w.of(w.ada, "carrier")
			return a.AvatarGiven == given && a.AvatarBehind == behind && a.AvatarDetail == detail
		}
	}
	w.until("it receives", func() bool { return len(w.carrier.Used("c1")) > 0 })
	first := change("one")
	w.until("it has hers", is(first, false, ""))
	if got := w.carrier.Avatars("c1"); !slices.Equal(got, []string{"one"}) {
		t.Errorf("it was given %q", got)
	}

	w.carrier.RefuseAvatars("It is\ntoo dark")
	second := change("two")
	w.until("it keeps the one before", is(first, true, "It is too dark"))
	w.carrier.RefuseAvatars("")
	w.passes(10*time.Minute, "it is asked again", is(second, false, ""))

	// After a restart nothing is given twice.
	w.stop()
	w.run()
	third := change("three")
	w.until("it has the third", is(third, false, ""))
	if got := w.carrier.Avatars("c1"); !slices.Equal(got, []string{"one", "two", "three"}) {
		t.Errorf("it was given %q", got)
	}
	// One that could not say that it was given is given again.
	w.exec("UPDATE im_accounts SET avatar_file_id = NULL")
	w.Bell.Ring()
	w.until("it is given again", is(third, false, ""))
	if got := w.carrier.Avatars("c1"); len(got) != 4 {
		t.Errorf("it was given %q", got)
	}
}
