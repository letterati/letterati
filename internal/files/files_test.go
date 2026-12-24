package files_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/events"
	"github.com/letterati/letterati/internal/files"
	"github.com/letterati/letterati/internal/testpg"
	"github.com/letterati/letterati/internal/tests3"
)

const limit = 20 << 20

type world struct {
	*files.Store
	pool   *pgxpool.Pool
	clock  *clock.Fake
	bucket tests3.Bucket
}

func start(t *testing.T) world {
	t.Helper()
	w := world{pool: testpg.Pool(t), clock: clock.NewFake(time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC))}
	w.Store, w.bucket = tests3.Files(t, w.pool, w.clock, limit)
	return w
}

func store(t *testing.T, pool *pgxpool.Pool, c clock.Clock, url string, most int64) *files.Store {
	t.Helper()
	s, err := files.New(files.Options{Pool: pool, Clock: c, Log: slog.New(slog.DiscardHandler), URL: url, Max: most})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (w world) take(t *testing.T, name string, b []byte) events.File {
	t.Helper()
	f, err := w.Take(t.Context(), name, int64(len(b)), bytes.NewReader(b))
	if err != nil {
		t.Fatalf("take %s: %v", name, err)
	}
	return f
}

// stored lists what is in the storage, whole or in part.
func (w world) stored(t *testing.T) []string {
	t.Helper()
	var out []string
	for o := range w.bucket.ListObjects(t.Context(), w.bucket.Name, minio.ListObjectsOptions{Recursive: true}) {
		if o.Err != nil {
			t.Fatal(o.Err)
		}
		out = append(out, o.Key)
	}
	for o := range w.bucket.ListIncompleteUploads(t.Context(), w.bucket.Name, "", true) {
		if o.Err != nil {
			t.Fatal(o.Err)
		}
		out = append(out, "part of "+o.Key)
	}
	return out
}

func (w world) rows(t *testing.T) int {
	t.Helper()
	var n int
	if err := w.pool.QueryRow(t.Context(), "SELECT count(*) FROM files").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func noise(n int) []byte {
	b := make([]byte, n)
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // only has to be hard to press
	for i := range b {
		b[i] = byte(r.Uint32()) //nolint:gosec // any of its bits
	}
	return b
}

func TestAFileComesBackAsItWas(t *testing.T) {
	w := start(t)
	for name, tc := range map[string]struct {
		body []byte
		kind string
	}{
		"empty":                 {nil, "text/plain; charset=utf-8"},
		"a line":                {[]byte("hello\n"), "text/plain; charset=utf-8"},
		"bigger than a part":    {noise(17 << 20), "application/octet-stream"},
		"a page called a photo": {[]byte("<!DOCTYPE html><script>alert(1)</script>"), "text/html; charset=utf-8"},
		"a drawing":             {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), "text/plain; charset=utf-8"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, size := range []int64{int64(len(tc.body)), -1} {
				f, err := w.Take(t.Context(), "a.png", size, bytes.NewReader(tc.body))
				if err != nil {
					t.Fatal(err)
				}
				if f.Name != "a.png" || f.Type != tc.kind || f.Size != int64(len(tc.body)) || f.Width != 0 || f.Copy != "" {
					t.Errorf("got %+v", f)
				}
				row, err := w.Get(t.Context(), f.ID)
				if sum := sha256.Sum256(tc.body); err != nil || !bytes.Equal(row.Sha256, sum[:]) {
					t.Errorf("the hash is %x, %v", row.Sha256, err)
				}
				o, err := w.Open(t.Context(), f.ID)
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(o)
				_ = o.Close()
				if err != nil || !bytes.Equal(got, tc.body) {
					t.Errorf("read %d bytes, %v", len(got), err)
				}
			}
		})
	}
}

func TestNames(t *testing.T) {
	long := strings.Repeat("长", 100) + ".pdf"
	for in, want := range map[string]string{
		"report.pdf":              "report.pdf",
		"../../etc/passwd":        "passwd",
		`C:\Users\me\photo 1.jpg`: "photo 1.jpg",
		"a\nb\x00\x1b[31m.txt":    "a b [31m.txt",
		"invoice\u202egpj.exe":    "invoicegpj.exe",
		"..":                      "file",
		"":                        "file",
		"dir/":                    "file",
		".env":                    ".env",
		"年度 报告.docx":              "年度 报告.docx",
		"\xff\xfebad.txt":         "bad.txt",
	} {
		if got := events.FileName(in); got != want {
			t.Errorf("%q became %q, not %q", in, got, want)
		}
	}
	if got := events.FileName(long); len(got) > 200 || !strings.HasSuffix(got, "长.pdf") {
		t.Errorf("a long name became %q", got)
	}
}

func TestTooBig(t *testing.T) {
	w := start(t)
	// Known beforehand: nothing is read.
	if _, err := w.Take(t.Context(), "a", limit+1, iotest.ErrReader(errors.New("it was read"))); !errors.Is(err, files.ErrTooBig) {
		t.Errorf("got %v", err)
	}
	if n := w.rows(t); n != 0 {
		t.Errorf("%d files are written down", n)
	}
	// Not known: it stops where the limit is.
	endless := &counted{r: rand.NewChaCha8([32]byte{})}
	if _, err := w.Take(t.Context(), "a", -1, endless); !errors.Is(err, files.ErrTooBig) {
		t.Errorf("got %v", err)
	}
	if endless.n > limit+16<<20 { // what is read at a time
		t.Errorf("%d bytes were read", endless.n)
	}
	if err := w.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if left := w.stored(t); len(left) > 0 || w.rows(t) != 0 {
		t.Errorf("%v and %d rows are left", left, w.rows(t))
	}
}

type counted struct {
	r io.Reader
	n int64
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestOneThatBreaksOffIsNoFile(t *testing.T) {
	w := start(t)
	broken := errors.New("the line went dead")
	for _, n := range []int64{0, 100, 100_000, 18 << 20} {
		_, err := w.Take(t.Context(), "a", 19<<20, io.MultiReader(io.LimitReader(rand.NewChaCha8([32]byte{}), n), iotest.ErrReader(broken)))
		if !errors.Is(err, broken) {
			t.Errorf("after %d bytes: %v", n, err)
		}
	}
	// It ends before it should.
	if _, err := w.Take(t.Context(), "a", 100_000, bytes.NewReader(noise(5000))); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("got %v", err)
	}
	if err := w.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if left := w.stored(t); len(left) > 0 || w.rows(t) != 0 {
		t.Errorf("%v and %d rows are left", left, w.rows(t))
	}
}

func TestWhatNobodySentGoesAfterADay(t *testing.T) {
	w := start(t)
	ctx := t.Context()
	kept, unsent := w.take(t, "kept", []byte("a")), w.take(t, "unsent.png", drawn(t, 20, 10))
	say(t, w.pool, kept)
	// What a core leaves that is killed in the middle: a row, and some parts.
	killed := uuid.New()
	if _, err := w.pool.Exec(ctx, "INSERT INTO files (id, name, created_at) VALUES ($1, 'half', $2)", killed, w.clock.Now()); err != nil {
		t.Fatal(err)
	}
	core := minio.Core{Client: w.bucket.Client}
	upload, err := core.NewMultipartUpload(ctx, w.bucket.Name, killed.String(), minio.PutObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.PutObjectPart(ctx, w.bucket.Name, killed.String(), upload, 1, bytes.NewReader(noise(5<<20)), 5<<20, minio.PutObjectPartOptions{}); err != nil {
		t.Fatal(err)
	}

	w.clock.Advance(files.KeepUnsent - time.Minute)
	if err := w.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if left := w.stored(t); len(left) != 4 { // one has a copy
		t.Errorf("before a day is over there is %v", left)
	}
	w.clock.Advance(2 * time.Minute)
	if err := w.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if left := w.stored(t); !slices.Equal(left, []string{kept.ID.String()}) || w.rows(t) != 1 {
		t.Errorf("%v and %d rows are left", left, w.rows(t))
	}
	if _, err := w.Get(ctx, unsent.ID); !errors.Is(err, files.ErrNone) {
		t.Errorf("got %v", err)
	}
}

// say makes files part of a message, in no conversation.
func say(t *testing.T, pool *pgxpool.Pool, fs ...events.File) {
	t.Helper()
	if err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		_, _, err := events.Record(t.Context(), tx, events.New{RequestID: uuid.NewString(), Kind: events.KindMessage, Payload: events.Message{Files: fs}, At: time.Now()})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAFileIsInOneMessage(t *testing.T) {
	w := start(t)
	a, b := w.take(t, "a", []byte("a")), w.take(t, "b", []byte("b"))
	take := func(ids ...uuid.UUID) ([]events.File, bool) {
		var got []events.File
		var ok bool
		if err := pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) (err error) {
			got, ok, err = events.Take(t.Context(), tx, ids)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return got, ok
	}
	if got, ok := take(b.ID, a.ID); !ok || !slices.Equal(got, []events.File{b, a}) {
		t.Errorf("got %+v, %v", got, ok)
	}
	if _, ok := take(a.ID, a.ID); ok {
		t.Error("one file is in a message twice")
	}
	if _, ok := take(a.ID, uuid.New()); ok {
		t.Error("a file that is not there was taken")
	}
	say(t, w.pool, a)
	if _, ok := take(b.ID, a.ID); ok {
		t.Error("a file is in two messages")
	}
}

func TestWithoutTheStorage(t *testing.T) {
	pool, c := testpg.Pool(t), clock.NewFake(time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC))
	s := store(t, pool, c, "http://key:hunter2@127.0.0.1:1/bucket", limit)
	_, err := s.Take(t.Context(), "a", 1, strings.NewReader("a"))
	if !errors.Is(err, files.ErrStorage) || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v", err)
	}
	if err := s.Clear(t.Context()); !errors.Is(err, files.ErrStorage) {
		t.Errorf("got %v", err)
	}
}

func TestURLs(t *testing.T) {
	for _, raw := range []string{"", "s3://a:b@h/b", "http://h/b", "http://a@h/b", "http://a:hunter2@h", "http://a:hunter2@h/b/c", "http://a:hunter2@h:x/b"} {
		if _, err := files.Parse(raw); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: %v", raw, err)
		}
	}
	if u, err := files.Parse("https://key:a%2Fb%2Bc@h/b?region=r"); err != nil {
		t.Error(err)
	} else if secret, _ := u.User.Password(); secret != "a/b+c" {
		t.Errorf("the secret is %q", secret)
	}
}

// halves is a picture that is red on the left and blue on the right.
func halves(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{R: 255, A: 255}
			if x >= w/2 {
				c = color.RGBA{B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func drawn(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, halves(w, h)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (w world) copyOf(t *testing.T, f events.File) image.Image {
	t.Helper()
	b, err := w.Copy(t.Context(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 700<<10 || http.DetectContentType(b) != f.Copy {
		t.Errorf("the copy is %d bytes of %s, not %s", len(b), http.DetectContentType(b), f.Copy)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func red(c color.Color) bool  { r, g, b, _ := c.RGBA(); return r > 0xE000 && g < 0x2000 && b < 0x2000 }
func blue(c color.Color) bool { r, g, b, _ := c.RGBA(); return b > 0xE000 && g < 0x2000 && r < 0x2000 }

func TestTheCopyForModels(t *testing.T) {
	w := start(t)
	t.Run("a small one stays as it is", func(t *testing.T) {
		b := drawn(t, 300, 200)
		f := w.take(t, "a.png", b)
		got, err := w.Copy(t.Context(), f.ID)
		if f.Width != 300 || f.Height != 200 || f.Copy != "image/png" || err != nil || !bytes.Equal(got, b) {
			t.Errorf("got %+v, %v", f, err)
		}
	})
	t.Run("a big one gets smaller", func(t *testing.T) {
		b := drawn(t, 4000, 3001)
		f := w.take(t, "a.png", b)
		img := w.copyOf(t, f)
		if f.Width != 4000 || f.Height != 3001 || f.Copy != "image/jpeg" || img.Bounds().Dx() != 1568 || img.Bounds().Dy() != 1176 {
			t.Errorf("got %+v and a copy of %v", f, img.Bounds())
		}
		if !red(img.At(0, 0)) || !red(img.At(770, 1175)) || !blue(img.At(797, 0)) || !blue(img.At(1567, 1175)) {
			t.Error("it is not the same picture")
		}
		again, _ := w.Copy(t.Context(), w.take(t, "b.png", b).ID)
		if first, _ := w.Copy(t.Context(), f.ID); !bytes.Equal(first, again) {
			t.Error("the same picture has two copies")
		}
	})
	t.Run("a narrow one keeps a pixel", func(t *testing.T) {
		if img := w.copyOf(t, w.take(t, "a.png", drawn(t, 6000, 2))); img.Bounds().Dx() != 1568 || img.Bounds().Dy() != 1 {
			t.Errorf("the copy is %v", img.Bounds())
		}
	})
	t.Run("one full of noise is pressed harder", func(t *testing.T) {
		img := image.NewRGBA(image.Rect(0, 0, 1500, 1500))
		copy(img.Pix, noise(len(img.Pix)))
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
		var b bytes.Buffer
		_ = png.Encode(&b, img)
		w.copyOf(t, w.take(t, "a.png", b.Bytes()))
	})
	t.Run("what lets light through is on white", func(t *testing.T) {
		img := image.NewNRGBA(image.Rect(0, 0, 2000, 10))
		var b bytes.Buffer
		_ = png.Encode(&b, img)
		if r, g, bl, _ := w.copyOf(t, w.take(t, "a.png", b.Bytes())).At(5, 5).RGBA(); min(r, g, bl) < 0xF000 {
			t.Error("it is dark")
		}
	})
	t.Run("the first of a moving one", func(t *testing.T) {
		one := image.NewPaletted(image.Rect(0, 0, 40, 30), color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}})
		two := image.NewPaletted(one.Rect, one.Palette)
		for i := range two.Pix {
			two.Pix[i] = 1
		}
		var b bytes.Buffer
		if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{one, two}, Delay: []int{1, 1}}); err != nil {
			t.Fatal(err)
		}
		f := w.take(t, "a.gif", b.Bytes())
		if f.Type != "image/gif" || f.Copy != "image/jpeg" || !red(w.copyOf(t, f).At(20, 15)) {
			t.Errorf("got %+v", f)
		}
	})
	t.Run("one that a camera turned stands upright", func(t *testing.T) {
		// Where the red half is, that was on the left, after each way to hold it.
		for turn, at := range map[uint16]image.Point{1: {5, 15}, 2: {55, 15}, 3: {55, 15}, 4: {5, 15}, 5: {15, 5}, 6: {15, 5}, 7: {15, 55}, 8: {15, 55}} {
			var b bytes.Buffer
			_ = jpeg.Encode(&b, halves(60, 30), &jpeg.Options{Quality: 95})
			f := w.take(t, "a.jpg", turned(b.Bytes(), turn))
			img := w.copyOf(t, f)
			if size := img.Bounds().Size(); int(f.Width) != size.X || int(f.Height) != size.Y || (f.Width == 30) != (turn >= 5) {
				t.Errorf("turned %d: %+v and a copy of %v", turn, f, size)
			}
			if !red(img.At(at.X, at.Y)) {
				t.Errorf("turned %d: %v is not red", turn, at)
			}
		}
	})
	t.Run("one that is too big to open", func(t *testing.T) {
		b := drawn(t, 1, 1)
		// It says that it is 60000 by 60000, as one made to do harm would.
		binary.BigEndian.PutUint32(b[16:], 60000)
		binary.BigEndian.PutUint32(b[20:], 60000)
		binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
		f := w.take(t, "a.png", b)
		if f.Width != 60000 || f.Copy != "" {
			t.Errorf("got %+v", f)
		}
	})
	t.Run("one that is broken", func(t *testing.T) {
		if f := w.take(t, "a.png", drawn(t, 300, 200)[:200]); f.Type != "image/png" || f.Width != 300 || f.Copy != "" {
			t.Errorf("got %+v", f)
		}
		if f := w.take(t, "a.jpg", []byte("\xFF\xD8\xFF\xE1")); f.Type != "image/jpeg" || f.Width != 0 || f.Copy != "" {
			t.Errorf("got %+v", f)
		}
	})
}

// turned puts into a JPEG how the camera was held.
func turned(b []byte, turn uint16) []byte {
	exif := []byte("Exif\x00\x00MM\x00\x2A\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01")
	exif = binary.BigEndian.AppendUint16(exif, turn)
	exif = append(exif, 0, 0, 0, 0, 0, 0)
	head := binary.BigEndian.AppendUint16([]byte{0xFF, 0xD8, 0xFF, 0xE1}, uint16(len(exif)+2)) //nolint:gosec // short
	return slices.Concat(head, exif, b[2:])
}

// A gigabyte goes to a storage that throws it away. Neither is it on a disk, nor
// does the core ever hold much of it.
func TestABigFileDoesNotFillTheMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("moves a gigabyte; skipped with -short")
	}
	var got int64
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		q := r.URL.Query()
		type done struct {
			XMLName  xml.Name
			Bucket   string
			Key      string
			UploadId string //nolint:revive,staticcheck // the protocol's name
			ETag     string
		}
		switch {
		case r.Method == http.MethodPut:
			got += n
			w.Header().Set("ETag", `"e"`)
		case r.Method == http.MethodPost && q.Has("uploads"):
			_ = xml.NewEncoder(w).Encode(done{XMLName: xml.Name{Local: "InitiateMultipartUploadResult"}, UploadId: "u"})
		case r.Method == http.MethodPost:
			_ = xml.NewEncoder(w).Encode(done{XMLName: xml.Name{Local: "CompleteMultipartUploadResult"}, Bucket: "bucket", ETag: `"e"`})
		}
	}))
	defer sink.Close()
	const size = 1 << 30
	s := store(t, testpg.Pool(t), clock.Real{}, strings.Replace(sink.URL, "http://", "http://a:b@", 1)+"/bucket", size)

	stop, peak := make(chan struct{}), make(chan uint64)
	go func() {
		var m runtime.MemStats
		var most uint64
		for {
			runtime.ReadMemStats(&m)
			most = max(most, m.HeapAlloc)
			select {
			case <-stop:
				peak <- most
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	f, err := s.Take(context.Background(), "big", -1, io.LimitReader(zeros{}, size))
	close(stop)
	if most := <-peak; most > 150<<20 {
		t.Errorf("the memory grew to %d MB", most>>20)
	}
	if err != nil || f.Size != size || got < size {
		t.Errorf("got %+v, %v, and the storage %d bytes", f, err, got)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
