package daemon

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/gif"
	_ "image/jpeg" // the kinds of pictures that a sticker is made of
	"image/png"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/letterati/letterati/internal/prompt/help"
	"github.com/letterati/letterati/internal/space/daemon/thorvg"
)

// The stickers that Telegram takes, which are the narrowest of all: a picture or a video
// has 512 pixels on its longer side. The core checks what it gets once more
// (internal/stickers).
const (
	stickerSide     = 512
	maxPictureKB    = 512
	maxVideoKB      = 256
	maxVideoSeconds = 3.0
	maxVideoRate    = 30
)

const (
	// maxStickerSource is how big a file is taken to make one of, and maxPixels how big a
	// picture is opened: it takes up to eight bytes of memory for each.
	maxStickerSource = 64 << 20
	maxPixels        = 50_000_000
	// ffmpegWait is how long one run of it may take.
	ffmpegWait = 5 * time.Minute
)

// readied is a sticker made of a file of the agent's: the file itself where it is one
// already, and else another, which clear removes.
type readied struct {
	path, still string
	made        []string
}

func (r *readied) clear() {
	for _, p := range r.made {
		_ = os.Remove(p)
	}
}

// file makes an empty one that clear removes, with this ending.
func (r *readied) file(ending string) (string, *problem) {
	f, err := os.CreateTemp("", "letterati-sticker-*"+ending)
	if err != nil {
		return "", &problem{text: "sticker_temporary", detail: err.Error()}
	}
	_ = f.Close()
	r.made = append(r.made, f.Name())
	return f.Name(), nil
}

// readySticker makes a sticker of a file: a picture is fitted to its size, and a GIF that
// moves or a video becomes a WebM, with the ffmpeg of the Space. A .tgs is one already.
// Nothing is cut off or made worse than it has to be without a word: what does not fit is
// refused, and why is said.
func readySticker(ctx context.Context, path string) (*readied, *problem) {
	of := help.File{Path: path}
	f, info, err := openRegular(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &problem{text: "sticker_missing", file: of}
	}
	if err != nil {
		return nil, &problem{text: "sticker_unread", detail: err.Error(), file: of}
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxStickerSource+1))
	if err != nil {
		return nil, &problem{text: "sticker_unread", detail: err.Error(), file: of}
	}
	if info.Size() > maxStickerSource || len(data) > maxStickerSource {
		return nil, &problem{text: "sticker_big", file: of}
	}
	r := &readied{}
	var bad *problem
	switch kind := http.DetectContentType(data); kind {
	case "application/x-gzip":
		r.path = path
		// Without a picture it is a sticker all the same: whether it is right, the core
		// finds out.
		if frames, _, err := thorvg.Frames(ctx, data, 2); err == nil {
			r.still, _ = r.picture(frames[1], "sticker_unread", of)
		}
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		if kind == "image/gif" {
			if g, err := gif.DecodeConfig(bytes.NewReader(data)); err == nil && g.Width*g.Height > maxPixels {
				of.Width, of.Height = g.Width, g.Height
				return nil, &problem{text: "sticker_pixels", file: of}
			}
			if moves(data) {
				bad = r.fromVideo(ctx, path, of)
				break
			}
		}
		img, why := decode(data)
		if why != nil {
			why.file.Path = path
			return nil, why
		}
		r.path, bad = r.picture(img, "sticker_broken", of)
	case "video/webm", "video/mp4", "video/avi":
		bad = r.fromVideo(ctx, path, of)
	default:
		switch strings.ToLower(filepath.Ext(path)) {
		case ".mp4", ".m4v", ".mov", ".mkv", ".webm", ".avi": // a video that Go does not know
			bad = r.fromVideo(ctx, path, of)
		default:
			return nil, &problem{text: "sticker_kind", file: of}
		}
	}
	if bad != nil {
		r.clear()
		return nil, bad
	}
	return r, nil
}

// moves reports whether a GIF has more than one frame. It counts them without unpacking
// any, for there may be thousands: a frame begins with a descriptor.
func moves(data []byte) bool {
	const head = 13
	if len(data) < head {
		return false
	}
	table := func(flags byte) int {
		if flags&0x80 == 0 {
			return 0
		}
		return 3 << (flags&7 + 1)
	}
	at, frames := head+table(data[10]), 0
	// blocks goes past the blocks of data, of which the last is empty.
	blocks := func() {
		for at < len(data) && data[at] != 0 {
			at += int(data[at]) + 1
		}
		at++
	}
	for at < len(data) {
		switch data[at] {
		case 0x21: // an extension, with its kind
			at += 2
			blocks()
		case 0x2c: // a frame
			if frames++; frames > 1 {
				return true
			}
			if at+9 >= len(data) {
				return false
			}
			at += 11 + table(data[at+9]) // and how many bits its codes begin with
			blocks()
		default:
			return false
		}
	}
	return false
}

// decode opens a picture. The problem has no path.
func decode(data []byte) (image.Image, *problem) {
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, &problem{text: "sticker_broken", detail: err.Error()}
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width > maxPixels/c.Height {
		return nil, &problem{text: "sticker_pixels", file: help.File{Width: c.Width, Height: c.Height}}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, &problem{text: "sticker_broken", detail: err.Error()}
	}
	return img, nil
}

// picture writes a picture as a sticker. broken is the text for when it cannot.
func (r *readied) picture(img image.Image, broken string, of help.File) (string, *problem) {
	of.Width, of.Height = fit(img.Bounds(), stickerSide)
	small := image.NewNRGBA(image.Rect(0, 0, of.Width, of.Height))
	draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, small); err != nil {
		return "", &problem{text: broken, detail: err.Error(), file: of}
	}
	if of.KB, of.MaxKB = kilobytes(int64(out.Len())), maxPictureKB; of.KB > maxPictureKB {
		return "", &problem{text: "sticker_heavy", file: of}
	}
	path, bad := r.file(".png")
	if bad != nil {
		return "", bad
	}
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		return "", &problem{text: "sticker_temporary", detail: err.Error()}
	}
	return path, nil
}

// fit is how big a picture is when its longer side is this long.
func fit(b image.Rectangle, side int) (w, h int) {
	other := func(short, long int) int {
		return max(1, int(math.Round(float64(short)*float64(side)/float64(long))))
	}
	if b.Dx() >= b.Dy() {
		return side, other(b.Dy(), b.Dx())
	}
	return other(b.Dx(), b.Dy()), side
}

func kilobytes(size int64) int { return int((size + 1023) >> 10) }

// fromVideo makes a WebM without sound of a video, and a still picture of it.
func (r *readied) fromVideo(ctx context.Context, path string, of help.File) *problem {
	tool, err := exec.LookPath("ffmpeg")
	if err != nil {
		return &problem{text: "sticker_no_ffmpeg", file: of}
	}
	// A little more than may be, to tell what is too long without reading all of it.
	const most = maxVideoSeconds + 0.5
	v, err := probe(ctx, tool, path, most)
	if err != nil {
		return &problem{text: "sticker_unread_video", detail: err.Error(), file: of}
	}
	if of.Seconds = v.seconds; v.seconds > maxVideoSeconds+0.001 {
		if of.Longer = v.more; v.more {
			of.Seconds = most
		}
		return &problem{text: "sticker_long", file: of}
	}
	out, bad := r.file(".webm")
	if bad != nil {
		return bad
	}
	side := strconv.Itoa(stickerSide)
	rate := v.rate
	if !(rate > 0 && rate <= maxVideoRate) {
		rate = maxVideoRate
	}
	args := append(v.decoder(), "-i", path, "-map", "0:v:0", "-an", "-sn", "-dn", "-map_metadata", "-1", "-vf",
		"fps="+strconv.FormatFloat(rate, 'f', -1, 64)+",scale=w='if(gte(iw,ih),"+side+",-2)':h='if(gte(iw,ih),-2,"+side+")'",
		"-c:v", "libvpx-vp9", "-pix_fmt", "yuva420p", "-deadline", "good", "-cpu-used", "2", "-row-mt", "1")
	// First as good as it is worth, and if that is too big with as many bits as there is
	// room for in the seconds it plays.
	bits := strconv.Itoa(int((maxVideoKB - 16) << 10 * 8 / max(v.seconds, 0.1)))
	for _, quality := range [][]string{
		{"-crf", "34", "-b:v", "0"},
		{"-crf", "50", "-b:v", bits, "-maxrate", bits, "-bufsize", bits},
	} {
		if _, err := ffmpeg(ctx, tool, "", nil, append(append(append([]string{}, args...), quality...), "-f", "webm", "-y", out)...); err != nil {
			return &problem{text: "sticker_unmade", detail: err.Error(), file: of}
		}
		info, err := os.Stat(out)
		if err != nil {
			return &problem{text: "sticker_temporary", detail: err.Error()}
		}
		if of.KB, of.MaxKB = kilobytes(info.Size()), maxVideoKB; of.KB > maxVideoKB {
			continue
		}
		r.path = out
		if img, err := middle(ctx, tool, out); err == nil {
			r.still, _ = r.picture(img, "sticker_unread", of)
		}
		return nil
	}
	return &problem{text: "sticker_heavy_video", file: of}
}

// probed is what there is to know of a video.
type probed struct {
	frames  int
	seconds float64
	// more says that it goes on after the seconds that were looked at.
	more          bool
	width, height int
	// rate is in frames a second, or 0 when the file does not say.
	rate  float64
	codec string
	// alpha says that this ffmpeg has the decoder of libvpx. Its own for VP9 loses what is
	// transparent.
	alpha bool
}

// decoder is what goes before the file for ffmpeg to read it with.
func (p probed) decoder() []string {
	if p.codec == "vp9" && p.alpha {
		return []string{"-c:v", "libvpx-vp9"}
	}
	return nil
}

var (
	streamLine = regexp.MustCompile(`Stream #0:\d+[^:]*: Video: ([0-9a-z_]+)[^\n]*?, (\d{1,5})x(\d{1,5})[^\n]*`)
	rateWord   = regexp.MustCompile(`, (\d+(?:\.\d+)?) fps`)
	frameLine  = regexp.MustCompile(`(?m)^frame=\s*(\d+)$`)
	timeLine   = regexp.MustCompile(`(?m)^out_time_us=(\d+)$`)
)

// probe unpacks the first seconds of a video to see what is in it. It does so with ffmpeg
// itself, since ffprobe is not always there with it.
func probe(ctx context.Context, tool, path string, seconds float64) (probed, error) {
	var p probed
	if all, err := ffmpeg(ctx, tool, "", nil, "-decoders"); err == nil {
		p.alpha = bytes.Contains(all, []byte(" libvpx-vp9 "))
	}
	ctx, cancel := context.WithTimeout(ctx, ffmpegWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, "-hide_banner", "-nostdin", "-i", path, "-map", "0:v:0", //nolint:gosec // the agent's own file, in its own Space
		"-t", strconv.FormatFloat(seconds, 'f', 3, 64), "-f", "null", "-progress", "pipe:1", "-nostats", "-")
	var out, said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &said
	if err := cmd.Run(); err != nil {
		return p, failed(err, said.String())
	}
	in, _, _ := strings.Cut(said.String(), "Output #0")
	stream := streamLine.FindStringSubmatch(in)
	frames, times := frameLine.FindAllStringSubmatch(out.String(), -1), timeLine.FindAllStringSubmatch(out.String(), -1)
	if stream == nil || len(frames) == 0 || len(times) == 0 {
		return p, errors.New("no frames")
	}
	p.codec = stream[1]
	p.width, _ = strconv.Atoi(stream[2])
	p.height, _ = strconv.Atoi(stream[3])
	if rate := rateWord.FindStringSubmatch(stream[0]); rate != nil {
		p.rate, _ = strconv.ParseFloat(rate[1], 64)
	}
	p.frames, _ = strconv.Atoi(frames[len(frames)-1][1])
	us, _ := strconv.ParseInt(times[len(times)-1][1], 10, 64)
	p.seconds = float64(us) / 1e6
	p.more = p.seconds >= seconds-0.001
	if p.frames == 0 {
		return p, errors.New("no frames")
	}
	return p, nil
}

// ffmpeg runs it in a directory and returns what it writes to its output.
func ffmpeg(ctx context.Context, tool, dir string, in io.Reader, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, ffmpegWait)
	defer cancel()
	all := []string{"-hide_banner", "-loglevel", "error"}
	if in == nil {
		all = append(all, "-nostdin")
	}
	cmd := exec.CommandContext(ctx, tool, append(all, args...)...) //nolint:gosec // the agent's own files, in its own Space
	var out, said bytes.Buffer
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = dir, in, &out, &said
	if err := cmd.Run(); err != nil {
		return nil, failed(err, said.String())
	}
	return out.Bytes(), nil
}

// failed is why ffmpeg failed, with the last of what it said about it.
func failed(err error, said string) error {
	lines := strings.Split(strings.TrimSpace(said), "\n")
	last := []rune(strings.Join(lines[max(0, len(lines)-3):], " / "))
	return errors.New("ffmpeg: " + err.Error() + ": " + string(last[max(0, len(last)-500):]))
}

// picked is a filter that lets these frames through, by their numbers. They are timed
// anew, one after the other, so that no version of ffmpeg leaves one out or has one twice.
func picked(frames []int) []string {
	var each []string
	for _, n := range frames {
		each = append(each, "eq(n\\,"+strconv.Itoa(n)+")")
	}
	return []string{"-vf", "select='" + strings.Join(each, "+") + "',setpts=N/(25*TB)", "-r", "25", "-frames:v", strconv.Itoa(len(frames))}
}

// middle is the frame in the middle of a video.
func middle(ctx context.Context, tool, path string) (image.Image, error) {
	v, err := probe(ctx, tool, path, 60)
	if err != nil {
		return nil, err
	}
	args := append(v.decoder(), "-i", path, "-map", "0:v:0")
	args = append(args, picked([]int{v.frames / 2})...)
	out, err := ffmpeg(ctx, tool, "", nil, append(args, "-f", "image2pipe", "-c:v", "png", "pipe:1")...)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(out))
}
