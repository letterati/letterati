package spacetools

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/space"
)

// SecretPlace is where something goes that the user is to enter: into files of a Space, or to a
// command there.
type SecretPlace struct {
	Space uuid.UUID
	Name  string
	// Paths are those of the files on that machine, and Directory is where the command runs.
	Paths     []string
	Directory string
}

// SecretFiles finds out whether files can be written at some whole paths, of one Space, before
// the user is asked for what is to be in them: they are not to enter it in vain. A Result that
// is Refused says what is against it.
func (t *Tools) SecretFiles(ctx context.Context, c Call, paths []string, replace bool) (SecretPlace, Result, error) {
	var at SecretPlace
	for _, full := range paths {
		one, err := t.secretFile(ctx, c, full, replace)
		if err == nil && at.Name != "" && one.Space != at.Space {
			err = no(Result{Say: "secret_spaces", Names: []string{at.Name, one.Name}})
		}
		if err != nil {
			res, err := answered(err)
			return SecretPlace{}, res, err
		}
		one.Paths = append(at.Paths, one.Paths...)
		at = one
	}
	return at, Result{}, nil
}

func (t *Tools) secretFile(ctx context.Context, c Call, full string, replace bool) (SecretPlace, error) {
	in, name, err := t.place(ctx, c, full, "path")
	if err != nil {
		return SecretPlace{}, err
	}
	h, is := in.(*here)
	if !is {
		// Nothing that runs reaches the Drive, and its files are kept where others read them.
		return SecretPlace{}, no(Result{Say: "secret_in_drive"})
	}
	name = h.under(name)
	looking, looked := within(ctx, answerWithin)
	defer looked()
	f, err := h.MayWrite(looking, h.id, name)
	switch {
	case errors.Is(err, space.ErrMissing):
	case err != nil:
		return SecretPlace{}, h.refused(looking, err, "space_away")
	case f.Dir:
		return SecretPlace{}, no(Result{Say: "file_is_directory", Space: h.name, File: File{Path: f.Path}})
	case !replace:
		return SecretPlace{}, no(Result{Say: "file_there", Space: h.name, File: File{Path: f.Path}})
	}
	return SecretPlace{Space: h.id, Name: h.name, Paths: []string{name}}, nil
}

// SecretInput does so for a command that is to have it.
func (t *Tools) SecretInput(ctx context.Context, c Call, in, directory string) (SecretPlace, Result, error) {
	refuse := func(err error) (SecretPlace, Result, error) {
		res, err := answered(err)
		return SecretPlace{}, res, err
	}
	h, err := t.at(ctx, c, in)
	if err != nil {
		return refuse(err)
	}
	at := SecretPlace{Space: h.id, Name: h.name, Directory: h.under(directory)}
	if at.Directory == "" {
		return at, Result{}, nil
	}
	looking, looked := within(ctx, answerWithin)
	defer looked()
	f, err := h.Stat(looking, h.id, at.Directory)
	switch {
	case errors.Is(err, space.ErrMissing):
		return refuse(no(Result{Say: "file_missing", Space: h.name, File: File{Path: cut(space.Clean(at.Directory), 300)}}))
	case err != nil:
		return refuse(h.refused(looking, err, "space_away"))
	case !f.Dir:
		return refuse(no(Result{Say: "file_no_directory", Space: h.name, File: File{Path: f.Path}}))
	}
	return at, Result{}, nil
}
