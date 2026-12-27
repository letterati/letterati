package stickers

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"image"
	_ "image/png" // what a still sticker may be
	"io"
	"math"
	"net/http"

	_ "golang.org/x/image/webp"

	"github.com/letterati/letterati/internal/events"
)

// What Telegram takes as a sticker (https://core.telegram.org/stickers), which every
// sticker keeps to: the same file is then good wherever stickers are sent.
const (
	Side       = 512
	MaxStatic  = 512 << 10
	MaxVideo   = 256 << 10
	MaxLottie  = 64 << 10
	MaxRate    = 60
	MaxSeconds = 3.0
	// maxDocument is how big an animated one may be once it is unpacked, and maxFile how
	// much is read of any file: those of a platform's own may be bigger than what it takes.
	maxDocument = 2 << 20
	maxFile     = 2 << 20
)

// FileError says why a file is no sticker.
type FileError struct {
	// Why is one of the constants below.
	Why string
	// The rest is what the file has, where Why is about that.
	Size                int64
	Width, Height, Rate float64
	Seconds             float64
}

func (e *FileError) Error() string { return "no sticker: " + e.Why }

const (
	// FileKind means that no sticker is of this kind, FilePhoto that it is a JPEG or GIF,
	// and FileBroken that it cannot be read.
	FileKind   = "kind"
	FilePhoto  = "photo"
	FileBroken = "broken"
	// FileCodec means that a WebM is not coded as VP9, and FileMark that an animated one
	// does not say of itself that it is a sticker ("tgs": 1).
	FileCodec = "codec"
	FileMark  = "mark"
	// FileBig, FileSide, FileRate and FileLong are about its size, its sides, its frames in
	// a second and its length.
	FileBig  = "big"
	FileSide = "side"
	FileRate = "rate"
	FileLong = "long"
)

// Check tells by what is in a file which format of a sticker it is. An error is a FileError,
// or what r gave. Those a platform has as stickers are taken as they are, and only asked
// what they are.
func Check(r io.Reader, platforms bool) (format string, err error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxFile+1))
	if err != nil {
		return "", fmt.Errorf("read a sticker: %w", err)
	}
	size := int64(len(raw))
	big := func(most int64) error {
		if size > maxFile || !platforms && size > most {
			return &FileError{Why: FileBig, Size: size}
		}
		return nil
	}
	switch kind := http.DetectContentType(raw); kind {
	case "video/webm":
		if !bytes.Contains(raw[:min(len(raw), 64<<10)], []byte("V_VP9")) {
			return "", &FileError{Why: FileCodec}
		}
		return events.StickerVideo, big(MaxVideo)
	case "application/x-gzip":
		if err := big(MaxLottie); err != nil {
			return "", err
		}
		return events.StickerAnimated, lottie(raw, platforms)
	case "image/png", "image/webp":
		if err := big(MaxStatic); err != nil {
			return "", err
		}
		c, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return "", &FileError{Why: FileBroken}
		}
		if max(c.Width, c.Height) > Side {
			return "", &FileError{Why: FileSide, Width: float64(c.Width), Height: float64(c.Height)}
		}
		return events.StickerStatic, nil
	case "image/jpeg", "image/gif":
		return "", &FileError{Why: FilePhoto}
	}
	return "", &FileError{Why: FileKind}
}

// lottie checks a gzipped Lottie document. A sticker that misses one of these arrives as a
// file, and Telegram says nothing of it.
func lottie(raw []byte, platforms bool) error {
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return &FileError{Why: FileBroken}
	}
	document, err := io.ReadAll(io.LimitReader(z, maxDocument+1))
	if err != nil || len(document) > maxDocument {
		return &FileError{Why: FileBroken}
	}
	var d struct {
		TGS  *float64 `json:"tgs"`
		W    float64  `json:"w"`
		H    float64  `json:"h"`
		Rate float64  `json:"fr"`
		From float64  `json:"ip"`
		To   float64  `json:"op"`
		// Layers tells it from any other JSON.
		Layers json.RawMessage `json:"layers"`
	}
	if err := json.Unmarshal(document, &d); err != nil || d.Layers == nil {
		return &FileError{Why: FileBroken}
	}
	seconds := (d.To - d.From) / d.Rate
	switch {
	case platforms:
	case d.TGS == nil || *d.TGS != 1:
		return &FileError{Why: FileMark}
	case d.W != Side || d.H != Side:
		return &FileError{Why: FileSide, Width: d.W, Height: d.H}
	case !(d.Rate > 0) || d.Rate > MaxRate:
		return &FileError{Why: FileRate, Rate: d.Rate}
	case !(seconds > 0) || math.IsInf(seconds, 0) || seconds > MaxSeconds+1e-9:
		return &FileError{Why: FileLong, Seconds: seconds}
	}
	return nil
}
