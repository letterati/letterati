package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/letterati/letterati/internal/space/daemon/thorvg"
)

// The formats of stickers, which are told apart by what is in the file.
const (
	stickerStatic = iota + 1
	stickerAnimated
	stickerVideo
)

// opened is a sticker that the core wrote into the Space.
type opened struct {
	path   string
	data   []byte
	format int
}

// openSticker returns a *problem for a file that is no sticker.
func openSticker(path string) (*opened, error) {
	f, _, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	s := &opened{path: path}
	if s.data, err = io.ReadAll(io.LimitReader(f, maxStickerSource)); err != nil {
		return nil, err
	}
	switch kind := http.DetectContentType(s.data); kind {
	case "video/webm":
		s.format = stickerVideo
	case "application/x-gzip":
		s.format = stickerAnimated
	case "image/png", "image/webp", "image/jpeg", "image/gif":
		s.format = stickerStatic
	default:
		return nil, &problem{text: "why_format"}
	}
	return s, nil
}

// beside makes a new file next to the sticker, called as it is with something added, and
// has write fill it. When that fails there is no file.
func (s *opened) beside(added, ending string, write func(*os.File) error) (string, error) {
	stem := strings.TrimSuffix(s.path, filepath.Ext(s.path)) + added
	f, err := newFile(func(n int) string {
		if n > 1 {
			return fmt.Sprintf("%s-%d%s", stem, n, ending)
		}
		return stem + ending
	})
	if err != nil {
		return "", err
	}
	if err := errors.Join(write(f), f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// maxNames is how many names are tried for a file.
const maxNames = 100

// newFile makes one under the first name that is free: nothing that is there is ever
// overwritten.
func newFile(name func(n int) string) (*os.File, error) {
	for n := 1; ; n++ {
		f, err := os.OpenFile(name(n), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // an ordinary file of the agent's
		if errors.Is(err, fs.ErrExist) && n < maxNames {
			continue
		}
		return f, err
	}
}

// frames puts n frames of a sticker that moves into files, from its whole length: at 0, at
// a fraction 1/n of it, and so on, since after the last one it begins again. What it made
// it returns also with an error.
func (s *opened) frames(ctx context.Context, n int) (made []string, err error) {
	var pictures [][]byte
	if s.format == stickerAnimated {
		drawn, _, err := thorvg.Frames(ctx, s.data, n)
		if err != nil {
			return nil, err
		}
		for _, img := range drawn {
			var b bytes.Buffer
			if err := png.Encode(&b, img); err != nil {
				return nil, err
			}
			pictures = append(pictures, b.Bytes())
		}
	} else if pictures, err = s.videoFrames(ctx, n); err != nil {
		return nil, err
	}
	for i, p := range pictures {
		path, err := s.beside("-frame-"+strconv.Itoa(i+1), ".png", func(f *os.File) error {
			_, err := f.Write(p)
			return err
		})
		if err != nil {
			return made, err
		}
		made = append(made, path)
	}
	return made, nil
}

// videoFrames are fewer than n when the video has no more.
func (s *opened) videoFrames(ctx context.Context, n int) ([][]byte, error) {
	tool, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, &problem{text: "why_ffmpeg"}
	}
	v, err := probe(ctx, tool, s.path, 60)
	if err != nil {
		return nil, err
	}
	n = min(n, v.frames)
	wanted := make([]int, n)
	for i := range wanted {
		wanted[i] = i * v.frames / n
	}
	dir, err := os.MkdirTemp(filepath.Dir(s.path), Unfinished+"frames-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	args := append(v.decoder(), "-i", s.path, "-map", "0:v:0")
	// In that directory, since a % in its own path would be taken for a number.
	if _, err := ffmpeg(ctx, tool, dir, nil, append(append(args, picked(wanted)...), "-f", "image2", "%d.png")...); err != nil {
		return nil, err
	}
	out := make([][]byte, n)
	for i := range out {
		if out[i], err = os.ReadFile(filepath.Join(dir, strconv.Itoa(i+1)+".png")); err != nil { //nolint:gosec // written just now
			return nil, err
		}
	}
	return out, nil
}

// video makes an MP4 of a sticker that moves, for models that take videos. That has
// nothing transparent, so it is on white.
func (s *opened) video(ctx context.Context) (string, error) {
	if s.format == stickerStatic {
		return "", &problem{text: "why_still"}
	}
	tool, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", &problem{text: "why_ffmpeg"}
	}
	return s.beside("", ".mp4", func(f *os.File) error {
		h264 := []string{"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "veryfast", "-crf", "23", "-movflags", "+faststart", "-an", "-f", "mp4", "-y", f.Name()}
		if s.format == stickerAnimated {
			return s.drawVideo(ctx, tool, h264)
		}
		v, err := probe(ctx, tool, s.path, 60)
		if err != nil {
			return err
		}
		if !(v.rate > 0 && v.rate <= 120) {
			v.rate = maxVideoRate
		}
		on := fmt.Sprintf("color=c=white:s=%dx%d:r=%g[white];[white][0:v]overlay=shortest=1,scale=trunc(iw/2)*2:trunc(ih/2)*2,format=yuv420p", v.width, v.height, v.rate)
		_, err = ffmpeg(ctx, tool, "", nil, append(append(v.decoder(), "-i", s.path, "-filter_complex", on), h264...)...)
		return err
	})
}

// drawVideo has ThorVG draw the frames while ffmpeg takes them.
func (s *opened) drawVideo(ctx context.Context, tool string, to []string) error {
	r, w := io.Pipe()
	taken := make(chan error, 1)
	go func() {
		_, err := ffmpeg(ctx, tool, "", r, append([]string{
			"-f", "rawvideo", "-pix_fmt", "rgb24", "-s", fmt.Sprintf("%dx%d", thorvg.Side, thorvg.Side), "-r", strconv.Itoa(maxVideoRate), "-i", "pipe:0",
		}, to...)...)
		_ = r.CloseWithError(errTaken)
		taken <- err
	}()
	_, err := thorvg.Each(ctx, s.data, maxVideoRate, func(img *image.NRGBA) error {
		_, err := w.Write(onWhite(img))
		return err
	})
	_ = w.CloseWithError(err)
	if ended := <-taken; err == nil || errors.Is(err, errTaken) {
		return ended
	}
	return err
}

// errTaken means that ffmpeg takes no more frames. Why is in its own error.
var errTaken = errors.New("ffmpeg takes no more")

// onWhite are the red, green and blue of a picture that lies on white.
func onWhite(img *image.NRGBA) []byte {
	out := make([]byte, 0, len(img.Pix)/4*3)
	for i := 0; i+3 < len(img.Pix); i += 4 {
		a := uint32(img.Pix[i+3])
		for _, c := range img.Pix[i : i+3] {
			out = append(out, byte((uint32(c)*a+255*(255-a)+127)/255)) //nolint:gosec // at most 255
		}
	}
	return out
}
