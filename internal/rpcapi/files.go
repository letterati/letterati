package rpcapi

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/speech"
	letterativ1 "github.com/letterati/letterati/rpc/letterati/v1"
)

// FilesPath is where files go in and out. They are no calls: a browser sends and
// shows them by itself, as they come and in parts.
const FilesPath = "/files/"

// Files serves FilesPath, for a session only and with errors as calls have them.
// A page sends one to it, with its name as ?name, and is answered with a File. What it
// sends to hear below that is a recording: it is answered with the words in that, and
// nothing is kept.
func Files(o Options) http.Handler {
	s := &fileServer{Options: o, errors: connect.NewErrorWriter()}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+FilesPath+"{$}", s.take)
	mux.HandleFunc("POST "+FilesPath+"hear", s.hear)
	mux.HandleFunc("GET "+FilesPath+"{id}", s.give)
	return &guard{Options: o, next: mux, errors: s.errors}
}

type fileServer struct {
	Options
	errors *connect.ErrorWriter
}

func (s *fileServer) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, files.ErrNone):
		err = connect.NewError(connect.CodeNotFound, files.ErrNone)
	case errors.Is(err, files.ErrTooBig):
		err = connect.NewError(connect.CodeResourceExhausted, files.ErrTooBig)
	case errors.Is(err, files.ErrStorage) && r.Context().Err() == nil:
		s.Log.Error("the file storage does not work", "err", err)
		err = connect.NewError(connect.CodeUnavailable, files.ErrStorage)
	case r.Context().Err() != nil, errors.Is(err, io.ErrUnexpectedEOF):
		err = connect.NewError(connect.CodeCanceled, errors.New("it did not arrive as a whole"))
	default:
		err = hide(s.Log, FilesPath, err)
	}
	_ = s.errors.Write(w, r, err) // whoever asked may have left
}

func (s *fileServer) take(w http.ResponseWriter, r *http.Request) {
	f, err := s.Files.Take(r.Context(), r.URL.Query().Get("name"), r.ContentLength, r.Body)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	body, err := protojson.Marshal(file(f))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body) //nolint:gosec // JSON, and called so
}

// hear returns what somebody says in a recording, for the user to look at before they
// send it. It is passed on as it comes. ?around is given for each conversation or
// agent it is for, by their ids.
func (s *fileServer) hear(w http.ResponseWriter, r *http.Request) {
	around, err := parse(r.URL.Query()["around"]...)
	if err == nil && r.ContentLength <= 0 {
		err = connect.NewError(connect.CodeInvalidArgument, errors.New("a recording comes with its length"))
	}
	words := ""
	if err == nil {
		words, err = s.Speech.Hear(r.Context(), speech.Recording{Size: r.ContentLength, Open: func(context.Context) (io.ReadCloser, error) {
			return r.Body, nil
		}}, around...)
	}
	switch {
	case errors.Is(err, speech.ErrTooLong):
		err = connect.NewError(connect.CodeResourceExhausted, speech.ErrTooLong)
	case errors.Is(err, speech.ErrUnknown):
		err = connect.NewError(connect.CodeInvalidArgument, speech.ErrUnknown)
	}
	if err != nil {
		// A browser that is still sending does not see an answer. Pages make no
		// recording longer than this.
		_, _ = io.CopyN(io.Discard, r.Body, 32<<20)
		s.fail(w, r, modelError(err))
		return
	}
	body, err := protojson.Marshal(&letterativ1.Heard{Text: words})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body) //nolint:gosec // JSON, and called so
}

// audible are the kinds of files a page can play, by their first bytes, and what a
// browser knows them as. A recording has the marks of a film without one.
var audible = map[string]string{
	"application/ogg": "audio/ogg", "video/webm": "audio/webm", "video/mp4": "audio/mp4", "audio/mpeg": "audio/mpeg",
}

// give sends a file, or a part of it. Whatever somebody sent, none of it runs
// as a page of Letterati's: only pictures are shown, of the kinds that cannot
// do anything, and everything else is there to be saved, without a word of what
// it is. A page that plays a voice message, or a sticker that is a video, asks with
// ?play, and is told what kind of sound or film it is; opened by itself, that too is
// only saved.
func (s *fileServer) give(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.fail(w, r, files.ErrNone)
		return
	}
	row, err := s.Files.Get(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	kind, tag, disposition, open := "application/octet-stream", id.String(), "attachment", s.Files.Open
	if files.Picture(row.Type) {
		kind, disposition = row.Type, "inline"
	}
	q := r.URL.Query()
	if q.Has("download") {
		disposition = "attachment"
	} else if q.Has("small") && small(row.Type, row.CopyType) {
		kind, tag, open = row.CopyType, tag+"-small", s.Files.OpenCopy
	} else if q.Has("play") && audible[row.Type] != "" {
		kind = audible[row.Type]
		if row.Type == "video/webm" {
			// A sticker that moves is one without sound.
			is, err := dbq.New(s.Pool).IsSticker(r.Context(), id)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			if is {
				kind = row.Type
			}
		}
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": row.Name}))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox; frame-ancestors 'none'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	// It never changes, but only a session may see it: the browser asks again,
	// and is told to take what it has.
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+tag+`"`)
	if r.Header.Get("If-None-Match") == h.Get("ETag") {
		w.WriteHeader(http.StatusNotModified) // without asking the storage
		return
	}
	o, err := open(r.Context(), id)
	if err != nil {
		for _, name := range []string{"Content-Disposition", "ETag", "Cache-Control"} {
			h.Del(name)
		}
		s.fail(w, r, err)
		return
	}
	defer func() { _ = o.Close() }()
	http.ServeContent(w, r, "", row.CreatedAt, o)
}

// small reports whether a page shows the copy of a picture in its place. That of
// a moving one stands still.
func small(kind, copied string) bool { return copied != "" && kind != "image/gif" }

func file(f events.File) *letterativ1.File {
	out := &letterativ1.File{Id: f.ID.String(), Name: f.Name, Type: f.Type, Size: f.Size, Small: small(f.Type, f.Copy), Voice: f.Voice, Sticker: sticker(f.Sticker)}
	if files.Picture(f.Type) || f.Sticker != nil {
		out.Width, out.Height = f.Width, f.Height
	}
	return out
}
