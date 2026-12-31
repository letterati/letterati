package im_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/im"
)

// A room is opened where the Web UI is now, whatever address an agent wrote; whoever is not
// the user learns neither that nor what a room is called.
func TestLinksToRooms(t *testing.T) {
	garden, trip, theirs := uuid.NewString(), uuid.NewString(), uuid.NewString()
	old, now := "https://old.example.org/rooms/", "https://new.example.org/rooms/"
	for _, c := range []struct{ public, said, text, without, doors string }{
		{"https://new.example.org/", "Done. [Look](" + old + garden + ").", "Done. [Look](" + now + garden + ").", "Done.", "Open “Garden *2*” " + now + garden},
		{"https://new.example.org", "Two:\n[a](/rooms/" + garden + ")\n" + old + trip, "Two:\n[a](" + now + garden + ")\n" + now + trip, "Two:", "Open “Garden *2*” " + now + garden + "|Open “Trip” " + now + trip},
		{"https://new.example.org", "[a](/rooms/" + garden + ")", "[a](" + now + garden + ")", `Garden \*2\*`, "Open “Garden *2*” " + now + garden},
		// A sentence would lack it, or something follows it.
		{"https://new.example.org", "It is in [a](" + old + trip + ")", "It is in [a](" + now + trip + ")", "", ""},
		{"https://new.example.org", "[a](" + old + trip + ")\nMore.", "[a](" + now + trip + ")\nMore.", "", ""},
		// Another Letterati's, code, and another page.
		{"https://new.example.org", "See:\n" + old + theirs, "See:\n" + old + theirs, "", ""},
		{"https://new.example.org", "```\n" + old + trip + "\n```", "```\n" + old + trip + "\n```", "", ""},
		{"https://new.example.org", "See:\n" + old + trip + "/files", "See:\n" + old + trip + "/files", "", ""},
		{"", "Done. [Look](/rooms/" + garden + ")", "Done. Look", "", ""},
	} {
		t.Run(c.said, func(t *testing.T) {
			w := newWorld(t)
			w.PublicURL, w.carrier.Limit.Text = c.public, 1000
			for id, topic := range map[string]string{garden: "Garden *2*", trip: "Trip"} {
				w.exec("INSERT INTO conversations (id, topic, created_at) VALUES ($1, $2, now())", id, topic)
			}
			w.connect(w.ada, "carrier", "c1", &kim)
			w.say(w.ada, c.said)
			w.until("it is sent", func() bool { return len(w.carrier.Sent("c1")) == 1 })
			got := w.carrier.Sent("c1")[0]
			if len(got.Doors) == 0 {
				got.Without = ""
			}
			if got.Text != c.text || got.Without != c.without || shown(got.Doors) != c.doors {
				t.Errorf("%q, or %q with %s", got.Text, got.Without, shown(got.Doors))
			}
		})
	}
	t.Run("to somebody else", func(t *testing.T) {
		w := newWorld(t)
		w.PublicURL, w.carrier.Limit.Text = "https://new.example.org", 1000
		w.exec("INSERT INTO conversations (id, topic, created_at) VALUES ($1, 'Garden', now())", garden)
		w.connect(w.ada, "carrier", "c1", &kim)
		w.must(w.rooms().SetRules(t.Context(), w.ada, true, 48))
		w.carrier.Write("c1", from(mira, "Hello."))
		w.until("she is heard", func() bool { return w.writes(w.ada, "Mira") == "Hello." })
		w.speaks(w.chat(w.ada, "Mira"), "Done. [Look](/rooms/"+garden+")")
		w.until("she gets it", func() bool { return len(w.carrier.Sent("c1")) == 1 })
		if got := w.carrier.Sent("c1")[0]; got.Text != "Done. [Look](/rooms/"+garden+")" || len(got.Doors) != 0 {
			t.Errorf("%+v", got)
		}
	})
}

func shown(doors []im.Door) string {
	var all []string
	for _, d := range doors {
		all = append(all, fmt.Sprint(d.Label, " ", d.URL))
	}
	return strings.Join(all, "|")
}
