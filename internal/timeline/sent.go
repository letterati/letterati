package timeline

import "github.com/google/uuid"

// Sent is how a request was put into words. The entries and the context say what it was
// made of, but not what everybody was called then, nor what the model was not shown.
// With this it can be told again, and whether that comes out the same.
type Sent struct {
	Language string `json:"language"`
	// Form is how what was said and what happened was written; 0 for a line of JSON with the
	// words below it, as it was at first.
	Form int `json:"form,omitempty"`
	// Name is what the agent was called, and User what it called the user.
	Name string `json:"name"`
	User string `json:"user,omitempty"`
	// RoomsAt is what the address of a room began with.
	RoomsAt string `json:"rooms_at,omitempty"`
	// Names are those of whoever the entries speak of, by their id as a person and as a
	// member.
	Names map[uuid.UUID]string `json:"names,omitempty"`
	// Guests are those among them who are from outside.
	Guests []uuid.UUID `json:"guests,omitempty"`
	// Spaces says that it had any.
	Spaces bool `json:"spaces,omitempty"`
	// Blind says that the model took no pictures, and Hidden are those that it was not
	// shown for another reason. Longest is how many characters it was shown of an entry;
	// 0 for all.
	Blind   bool        `json:"blind,omitempty"`
	Hidden  []uuid.UUID `json:"hidden,omitempty"`
	Longest int         `json:"longest,omitempty"`
	// Most is how many tokens the context could have before the agent summed it up.
	Most int `json:"most,omitempty"`
	// Digest is of the request but for the note at its end, and Before of the part of it
	// that the step before in the same context was sent, as it was put this time. When
	// that is not the Digest of that step, the provider had to read it anew. It is empty
	// for the first step.
	Digest string `json:"digest"`
	Before string `json:"before,omitempty"`
}

// FormTags is the Form in which messages and events are tags.
const FormTags = 1
