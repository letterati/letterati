package prompt

import (
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/im"
	"github.com/letterati/letterati/internal/rooms"
	"github.com/letterati/letterati/internal/secrets"
)

// Secret is what became of a call by which the user is asked for something that no model may
// see, or by which that is taken back.
type Secret struct {
	// Say is the name of the text that tells it.
	Say    string
	Number int64
	// Route is where else than on the web the user was told of it, and Reminds says that a
	// device of theirs may be.
	Route   im.Route
	Reminds bool
}

// Secret tells what became of such a call.
func (v Voice) Secret(s Secret) string { return v.write(s.Say, words{Secret: s}) }

// Wanting speaks of one of the things that the user was asked for.
func (w words) Wanting(r secrets.Request) words {
	w.Wanted = []secrets.Request{r}
	return w
}

// UserLet begins an event that is the user's doing, and below which the words of somebody
// stand, as with Tells.
func (w words) UserLet(event, from string) string {
	w.Speaker, w.Whose = Speaker{Name: w.Whom()}, from
	return w.Did(event)
}

// CodingSecret is what a coding agent alone with the user is told of something that it asked
// them for.
func CodingSecret(language string, s events.SecretSettled) string {
	s.Output = rooms.Quote(rooms.Breaks(s.Output)) // it stands below a line in brackets
	return Voice{Language: language}.write("coding_secret", words{Settled: s})
}
