package prompt

import "github.com/letterati/letterati/internal/spacetools"

// What a picture that an agent has drawn may be asked for with.
const (
	// MaxDrawing is how long the description may be, in characters, and MaxReferences how
	// many pictures may go with it.
	MaxDrawing    = 10_000
	MaxReferences = 6
)

// Drawing is what became of a picture that the agent wanted drawn.
type Drawing struct {
	// Say is the name of the text that tells it.
	Say string
	// Model drew it or was to, and Others are the other models that the agent can have draw.
	// Given is one it named that is none of them.
	Model, Given string
	Others       []string
	// Reference is the whole path of a file that is no picture to go by.
	Reference string
	// Problem is what went wrong with the model, by the names that Found has for it, Detail
	// what its provider says, and Minutes how long there was. Unsure says that it may have to
	// be paid for all the same.
	Problem, Detail string
	Minutes         int
	Unsure          bool
	// Cost is in dollars, where Priced says that it is known, and Estimated that it is
	// reckoned from public prices.
	Cost              float64
	Priced, Estimated bool
	// Type is what kind of picture it is, whatever its path ends with.
	Type string
	// Put is how it was put where it was wanted, or why it was not.
	Put spacetools.Result
	// Width and Height are those of the picture where the agent is shown it, and else zero.
	Width, Height int
}

// Drawing tells what became of a picture.
func (v Voice) Drawing(d Drawing) string { return v.write(d.Say, words{Draw: d, Space: d.Put}) }

// Painted is whether there is a picture, whatever became of it then.
func (d Drawing) Painted() bool { return d.Model != "" && d.Problem == "" }
