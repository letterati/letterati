package files

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // the kinds of pictures that can be opened
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"

	"github.com/google/uuid"
	scale "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

// The copy of a picture that a model is shown fits what every vendor takes, and
// needs no other for each. Anthropic makes one smaller by itself whose longer
// side is more than 1568 pixels, and refuses a request with more than twenty
// where one is over 2000. OpenAI refuses one of very many patches. Whole
// requests have limits too, from Gemini's 20 MB on, so the bytes count as well:
// internal/wake keeps to that.
const (
	CopySide = 1568
	maxCopy  = 700 << 10
	// maxPixels is how big a picture is opened at all: it takes up to eight bytes
	// of memory for each. A phone's best are of about 50 million.
	maxPixels = 50_000_000
)

// Picture reports whether a type, as Take finds it, is that of a picture that
// every browser shows and that runs nothing.
func Picture(kind string) bool {
	switch kind {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return true
	}
	return false
}

type picture struct {
	// Zero when its beginning does not say.
	width, height int32
	// None when it cannot be opened.
	copy     []byte
	copyType string
}

// picture measures a file that calls itself a picture, and makes the copy. Only
// what is wrong with the storage is an error.
func (s *Store) picture(ctx context.Context, id uuid.UUID, f dbq.FinishFileParams) (picture, error) {
	var p picture
	o, err := s.object(ctx, id.String())
	if err != nil {
		return p, err
	}
	defer func() { _ = o.Close() }()
	from := &source{r: o, left: f.Size}
	failed := func() error {
		if from.err != nil && !errors.Is(from.err, io.EOF) {
			return broken(from.err)
		}
		return nil
	}
	var head bytes.Buffer
	c, _, err := image.DecodeConfig(io.TeeReader(io.LimitReader(from, maxCopy), &head))
	if err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > math.MaxInt32 || c.Height > math.MaxInt32 {
		return p, failed()
	}
	turn := 1
	if f.Type == "image/jpeg" {
		turn = orientation(head.Bytes())
	}
	p.width, p.height = int32(c.Width), int32(c.Height) //nolint:gosec // checked above
	if turn >= 5 {
		p.width, p.height = p.height, p.width
	}
	if int64(c.Width)*int64(c.Height) > maxPixels {
		return p, nil
	}
	select {
	case s.open <- struct{}{}:
		defer func() { <-s.open }()
	case <-ctx.Done():
		return p, ctx.Err()
	}
	if _, err := o.Seek(0, io.SeekStart); err != nil {
		return p, broken(err)
	}
	from = &source{r: o, left: f.Size}
	var whole bytes.Buffer
	var r io.Reader = bufio.NewReader(from)
	// Every vendor takes these as they are, and a screenshot is easier to read.
	asIs := f.Type != "image/gif" && turn == 1 && f.Size <= maxCopy && max(c.Width, c.Height) <= CopySide
	if asIs {
		r = io.TeeReader(r, &whole)
	}
	img, _, err := image.Decode(r)
	if err != nil {
		return p, failed()
	}
	if asIs {
		if _, err := io.Copy(io.Discard, r); err != nil {
			return p, broken(err)
		}
		p.copy, p.copyType = whole.Bytes(), f.Type
		return p, nil
	}
	small := upright(shrink(img, CopySide), turn)
	for quality := 85; ; quality -= 15 {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, small, &jpeg.Options{Quality: quality}); err != nil {
			return p, nil //nolint:nilerr // it is a picture that no model can be shown
		}
		if out.Len() <= maxCopy {
			p.copy, p.copyType = out.Bytes(), "image/jpeg"
			return p, nil
		}
		if quality <= 25 {
			return p, nil
		}
	}
}

// onWhite is a picture as a JPEG on white, or nothing when it lets nothing through, cannot
// be opened or would become too big.
func onWhite(raw []byte) []byte {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return nil
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, shrink(img, CopySide), &jpeg.Options{Quality: 85}); err != nil || out.Len() > maxCopy {
		return nil
	}
	return out.Bytes()
}

// frame is the copy that a still picture of something that moves makes: the picture as it
// is, or nothing where it is of another kind or too big, or does not come. The file is
// worth having without it.
func frame(still io.Reader) picture {
	raw, err := io.ReadAll(io.LimitReader(still, maxCopy+1))
	kind := http.DetectContentType(raw)
	if err != nil || len(raw) > maxCopy || !Picture(kind) || kind == "image/gif" {
		return picture{}
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || c.Width <= 0 || c.Height <= 0 || max(c.Width, c.Height) > CopySide {
		return picture{}
	}
	return picture{width: int32(c.Width), height: int32(c.Height), copy: raw, copyType: kind} //nolint:gosec // checked above
}

// Square is how many pixels each side of an avatar has: as many as Telegram keeps, and
// more than the 240 that Feishu asks for.
const (
	Square        = 640
	squareQuality = 90
	// MaxAvatar is the biggest file that an avatar is made of, in bytes.
	MaxAvatar = 20 << 20
)

var (
	// ErrKind means that an avatar cannot be made of a file, since it is none of the
	// kinds of still pictures, and ErrShut that this one cannot be opened: it is
	// damaged, or too big for that.
	ErrKind = errors.New("this is no PNG, JPEG or WebP picture")
	ErrShut = errors.New("this picture is damaged or too big")
)

// Avatar makes of a file the picture that stands for somebody, and keeps it as Take
// does: the square in its middle, upright, on white where it lets something through,
// and always as a JPEG of the same size. So nothing of the file itself is shown to
// anybody or handed on. Of a picture that moves it is the first one.
func (s *Store) Avatar(ctx context.Context, id uuid.UUID) (events.File, error) {
	f, err := s.Get(ctx, id)
	switch {
	case err != nil:
		return events.File{}, err
	case f.Type != "image/png" && f.Type != "image/jpeg" && f.Type != "image/webp":
		return events.File{}, ErrKind
	case f.Width == nil || f.Height == nil || f.Size > MaxAvatar || int64(*f.Width)*int64(*f.Height) > maxPixels:
		return events.File{}, ErrShut
	}
	made, err := s.square(ctx, f)
	if err != nil {
		return events.File{}, err
	}
	return s.Take(ctx, "avatar.jpg", int64(len(made)), bytes.NewReader(made))
}

func (s *Store) square(ctx context.Context, f dbq.File) ([]byte, error) {
	o, err := s.object(ctx, f.ID.String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = o.Close() }()
	turn := 1
	if f.Type == "image/jpeg" {
		head, err := io.ReadAll(io.LimitReader(o, maxCopy))
		if err == nil {
			_, err = o.Seek(0, io.SeekStart)
		}
		if err != nil {
			return nil, broken(err)
		}
		turn = orientation(head)
	}
	select {
	case s.open <- struct{}{}:
		defer func() { <-s.open }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	from := &source{r: o, left: f.Size}
	img, _, err := image.Decode(bufio.NewReader(from))
	if err != nil {
		if from.err != nil && !errors.Is(from.err, io.EOF) {
			return nil, broken(from.err)
		}
		return nil, ErrShut
	}
	b := img.Bounds()
	side := min(b.Dx(), b.Dy())
	corner := image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2)
	whole, ok := img.(interface {
		SubImage(r image.Rectangle) image.Image
	})
	if !ok || side <= 0 {
		return nil, ErrShut // whatever is decoded here has parts
	}
	small := shrink(whole.SubImage(image.Rectangle{Min: corner, Max: corner.Add(image.Pt(side, side))}), Square)
	if side < Square {
		large := image.NewRGBA(image.Rect(0, 0, Square, Square))
		scale.CatmullRom.Scale(large, large.Bounds(), small, small.Bounds(), scale.Src, nil)
		small = large
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, upright(small, turn), &jpeg.Options{Quality: squareQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// shrink makes a picture fit a square, on white where it lets something through.
// Each pixel is the mean of the area it stands for, which it goes over line by
// line, so that it needs little memory beside the picture's own.
func shrink(src image.Image, side int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := sw, sh
	if long := max(sw, sh); long > side {
		dw, dh = max(1, sw*side/long), max(1, sh*side/long)
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	line := image.NewRGBA(image.Rect(0, 0, sw, 1))
	across, sum := make([]uint64, 3*dw), make([]uint64, 3*dw)
	// Along a side, a pixel of the source is as long as the result has pixels, and
	// one of the result as long as the source has. So a pixel of the source
	// lies on two of the result at most, and all is in whole numbers.
	for y, to := 0, 0; y < sh; y++ {
		draw.Draw(line, line.Bounds(), image.White, image.Point{}, draw.Src)
		draw.Draw(line, line.Bounds(), src, image.Pt(b.Min.X, b.Min.Y+y), draw.Over)
		clear(across)
		for x := range sw {
			at, first := split(x, dw, sw)
			for i := range 3 {
				v := uint64(line.Pix[4*x+i])
				across[3*at+i] += v * first
				if rest := uint64(dw) - first; rest > 0 { //nolint:gosec // a number of pixels
					across[3*(at+1)+i] += v * rest
				}
			}
		}
		_, first := split(y, dh, sh)
		for i, v := range across {
			sum[i] += v * first
		}
		if (y+1)*dh < (to+1)*sh {
			continue
		}
		area := uint64(sw) * uint64(sh) //nolint:gosec // a number of pixels
		for x := range dw {
			for i := range 3 {
				out.Pix[out.PixOffset(x, to)+i] = uint8((sum[3*x+i] + area/2) / area) //nolint:gosec // a mean of bytes
			}
			out.Pix[out.PixOffset(x, to)+3] = 255
		}
		to++
		for i, v := range across {
			sum[i] = v * (uint64(dh) - first) //nolint:gosec // a number of pixels
		}
	}
	return out
}

// split says on which pixel of the result the source's nth begins, of from in
// all, and how much of its length, which is to, lies on that one.
func split(n, to, from int) (at int, first uint64) {
	at = n * to / from
	return at, uint64(min((n+1)*to, (at+1)*from) - n*to) //nolint:gosec // never negative
}

// upright turns a picture as its camera says.
func upright(src *image.RGBA, turn int) *image.RGBA {
	if turn <= 1 || turn > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if turn >= 5 {
		out = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			var c color.RGBA
			switch turn {
			case 2:
				c = src.RGBAAt(w-1-x, y)
			case 3:
				c = src.RGBAAt(w-1-x, h-1-y)
			case 4:
				c = src.RGBAAt(x, h-1-y)
			case 5:
				c = src.RGBAAt(y, x)
			case 6:
				c = src.RGBAAt(y, h-1-x)
			case 7:
				c = src.RGBAAt(w-1-y, h-1-x)
			case 8:
				c = src.RGBAAt(w-1-y, x)
			}
			out.SetRGBA(x, y, c)
		}
	}
	return out
}

// orientation reads from the beginning of a JPEG how the camera was held, a
// number from 1 to 8 of the Exif standard; 1 is upright, and what it is when
// nothing says.
func orientation(b []byte) int {
	const upright = 1
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return upright
	}
	for b = b[2:]; len(b) >= 4 && b[0] == 0xFF; {
		kind, n := b[1], int(binary.BigEndian.Uint16(b[2:]))
		if n < 2 || len(b) < 2+n || kind == 0xDA { // the picture itself begins
			return upright
		}
		body := b[4 : 2+n]
		b = b[2+n:]
		if kind != 0xE1 || !bytes.HasPrefix(body, []byte("Exif\x00\x00")) || len(body) < 14 {
			continue
		}
		body = body[6:]
		var order binary.ByteOrder = binary.LittleEndian
		if body[0] == 'M' {
			order = binary.BigEndian
		}
		at := int(order.Uint32(body[4:]))
		if at < 0 || at > len(body)-2 {
			return upright
		}
		entries := body[at+2:]
		for range order.Uint16(body[at:]) {
			if len(entries) < 12 {
				return upright
			}
			if order.Uint16(entries) == 0x0112 {
				if v := int(order.Uint16(entries[8:])); v >= 1 && v <= 8 {
					return v
				}
				return upright
			}
			entries = entries[12:]
		}
		return upright
	}
	return upright
}
