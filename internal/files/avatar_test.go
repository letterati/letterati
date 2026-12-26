package files_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/google/uuid"

	"github.com/letterati/letterati/internal/files"
)

// vast has a PNG say that it is 60000 by 60000, as one made to do harm would.
func vast(b []byte) []byte {
	binary.BigEndian.PutUint32(b[16:], 60000)
	binary.BigEndian.PutUint32(b[20:], 60000)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

// Whatever is handed out as an avatar was drawn here: nothing of the file it was made of
// is left in it, and nothing that is no still picture becomes one.
func TestAvatar(t *testing.T) {
	t.Parallel()
	w := start(t)
	made := func(name string, b []byte) image.Image {
		t.Helper()
		f, err := w.Avatar(t.Context(), w.take(t, name, b).ID)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r, err := w.Open(t.Context(), f.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		img, kind, err := image.Decode(r)
		if err != nil || kind != "jpeg" || f.Type != "image/jpeg" || img.Bounds() != image.Rect(0, 0, files.Square, files.Square) {
			t.Fatalf("%s: %+v, %s, %v", name, f, kind, err)
		}
		return img
	}
	const near, far = files.Square / 8, files.Square * 7 / 8

	for name, size := range map[string][2]int{"wide": {3000, 900}, "small": {60, 40}} {
		if img := made(name, drawn(t, size[0], size[1])); !red(img.At(near, near)) || !blue(img.At(far, far)) {
			t.Errorf("%s: %v and %v", name, img.At(near, near), img.At(far, far))
		}
	}
	// What the camera wrote is heeded, and gone.
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, halves(800, 600), nil); err != nil {
		t.Fatal(err)
	}
	if img := made("turned", turned(photo.Bytes(), 6)); !red(img.At(near, near)) || !red(img.At(far, near)) || !blue(img.At(near, far)) {
		t.Error("it lies on its side")
	}
	var glass bytes.Buffer
	if err := png.Encode(&glass, image.NewNRGBA(image.Rect(0, 0, 700, 700))); err != nil {
		t.Fatal(err)
	}
	if got := color.GrayModel.Convert(made("glass", glass.Bytes()).At(near, near)); got != (color.Gray{Y: 255}) {
		t.Errorf("behind glass is %v", got)
	}

	var moving bytes.Buffer
	if err := gif.Encode(&moving, halves(300, 300), nil); err != nil {
		t.Fatal(err)
	}
	for name, no := range map[string]struct {
		b    []byte
		want error
	}{
		"a page":         {[]byte("<!doctype html><script>alert(1)</script>"), files.ErrKind},
		"a drawing":      {[]byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), files.ErrKind},
		"a GIF":          {moving.Bytes(), files.ErrKind},
		"a broken one":   {drawn(t, 300, 200)[:200], files.ErrShut},
		"a large one":    {vast(drawn(t, 1, 1)), files.ErrShut},
		"nothing at all": {nil, files.ErrKind},
	} {
		if f, err := w.Avatar(t.Context(), w.take(t, "a.png", no.b).ID); !errors.Is(err, no.want) {
			t.Errorf("%s: %+v, %v", name, f, err)
		}
	}
	if _, err := w.Avatar(t.Context(), uuid.New()); !errors.Is(err, files.ErrNone) {
		t.Errorf("one that is not there: %v", err)
	}
}
