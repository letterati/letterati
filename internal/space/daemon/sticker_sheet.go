package daemon

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"github.com/letterati/letterati/internal/prompt/help"
	"github.com/letterati/letterati/internal/space/daemon/thorvg"
)

// A sheet shows many stickers at once, in rows, each with the number that it has in the
// list. The names are only there: a font for all that they may be written in is bigger
// than all of the daemon.
const (
	sheetColumns = 6
	sheetCells   = 36
	cellSide     = 256
	// cellPad is the room around a picture, and labelScale how much bigger the numbers are
	// than the 7×13 pixels they come in.
	cellPad    = 8
	labelScale = 2
)

// cellGround is what is seen through a picture, and where there is none.
var (
	cellGround = image.NewUniform(color.Gray{Y: 0xe6})
	labelEdge  = image.NewUniform(color.Gray{Y: 0x40})
)

// emptied are the numbers of the cells that show nothing, for one reason, by its text.
type emptied struct {
	why     string
	numbers []int
}

// drawSheets puts the pictures of these files on sheets in a directory; an empty path
// stands for one that there is not. An error is a *problem, or what the system says, and
// then there are fewer sheets, or none.
func drawSheets(ctx context.Context, dir string, now time.Time, paths []string) (made []help.File, empty []emptied, err error) {
	pictures := make([]image.Image, len(paths))
	drawn := false
	for i, p := range paths {
		img, why := cellPicture(ctx, p)
		if pictures[i] = img; img != nil {
			drawn = true
			continue
		}
		at := slices.IndexFunc(empty, func(e emptied) bool { return e.why == why })
		if at < 0 {
			at, empty = len(empty), append(empty, emptied{why: why})
		}
		empty[at].numbers = append(empty[at].numbers, i+1)
	}
	if !drawn {
		return nil, empty, &problem{text: "why_no_pictures"}
	}
	sheets := (len(pictures) + sheetCells - 1) / sheetCells
	for i := range sheets {
		first := i * sheetCells
		cells := pictures[first:min(first+sheetCells, len(pictures))]
		stem := filepath.Join(dir, "sheet-"+now.Format("20060102-150405"))
		var of help.File
		if sheets > 1 {
			stem += "-" + strconv.Itoa(i+1)
			if of.Numbers = strconv.Itoa(first + 1); len(cells) > 1 {
				of.Numbers += fmt.Sprintf("–%d", first+len(cells))
			}
		}
		// Marked off otherwise than the number of the sheet, not to be taken for one.
		f, err := newFile(func(n int) string {
			if n > 1 {
				return fmt.Sprintf("%s_%d.png", stem, n)
			}
			return stem + ".png"
		})
		if err != nil {
			return made, empty, err
		}
		err = png.Encode(f, sheet(cells, min(sheetColumns, len(pictures)), first+1))
		if closed := f.Close(); err == nil {
			err = closed
		}
		if err != nil {
			_ = os.Remove(f.Name())
			return made, empty, err
		}
		of.Path = f.Name()
		made = append(made, of)
	}
	return made, empty, nil
}

// cellPicture is what a cell shows of a file, or why it shows nothing, by its text.
func cellPicture(ctx context.Context, path string) (image.Image, string) {
	if path == "" {
		return nil, "why_no_file"
	}
	s, err := openSticker(path)
	if err != nil {
		return nil, "why_unread"
	}
	switch s.format {
	case stickerAnimated:
		// Of two frames the second is that in the middle.
		if frames, _, err := thorvg.Frames(ctx, s.data, 2); err == nil {
			return frames[1], ""
		}
		return nil, "why_thorvg"
	case stickerVideo:
		tool, err := exec.LookPath("ffmpeg")
		if err != nil {
			return nil, "why_ffmpeg"
		}
		if img, err := middle(ctx, tool, path); err == nil {
			return img, ""
		}
		return nil, "why_no_frame"
	}
	img, bad := decode(s.data)
	if bad != nil {
		return nil, "why_unread"
	}
	return img, ""
}

// sheet draws the cells, numbered from first on.
func sheet(cells []image.Image, columns, first int) image.Image {
	rows := (len(cells) + columns - 1) / columns
	out := image.NewNRGBA(image.Rect(0, 0, columns*cellSide, rows*cellSide))
	draw.Draw(out, out.Bounds(), image.White, image.Point{}, draw.Src)
	for i, img := range cells {
		at := image.Pt(i%columns*cellSide, i/columns*cellSide)
		// White is left between the cells.
		cell := image.Rectangle{Min: at, Max: at.Add(image.Pt(cellSide, cellSide))}.Inset(1)
		draw.Draw(out, cell, cellGround, image.Point{}, draw.Src)
		if img != nil {
			w, h := fit(img.Bounds(), cellSide-2*cellPad)
			corner := at.Add(image.Pt((cellSide-w)/2, (cellSide-h)/2))
			draw.CatmullRom.Scale(out, image.Rectangle{Min: corner, Max: corner.Add(image.Pt(w, h))}, img, img.Bounds(), draw.Over, nil)
		}
		label(out, cell.Min, strconv.Itoa(first+i))
	}
	return out
}

// label writes a number into a corner, on white with a dark edge, so that it can be read
// on every picture.
func label(on draw.Image, at image.Point, text string) {
	face := basicfont.Face7x13
	small := image.NewNRGBA(image.Rect(0, 0, face.Advance*len(text)+4, face.Height+2))
	draw.Draw(small, small.Bounds(), labelEdge, image.Point{}, draw.Src)
	draw.Draw(small, small.Bounds().Inset(1), image.White, image.Point{}, draw.Src)
	(&font.Drawer{Dst: small, Src: image.Black, Face: face, Dot: fixed.P(2, 1+face.Ascent)}).DrawString(text)
	box := image.Rectangle{Min: at, Max: at.Add(small.Bounds().Size().Mul(labelScale))}
	draw.NearestNeighbor.Scale(on, box, small, small.Bounds(), draw.Src, nil)
}

// ranges writes numbers that go up in short: 1, 3–5, 9.
func ranges(numbers []int, comma string) string {
	var out []string
	for i := 0; i < len(numbers); i++ {
		from := i
		for i+1 < len(numbers) && numbers[i+1] == numbers[i]+1 {
			i++
		}
		switch i - from {
		case 0:
			out = append(out, strconv.Itoa(numbers[i]))
		case 1:
			out = append(out, strconv.Itoa(numbers[from]), strconv.Itoa(numbers[i]))
		default:
			out = append(out, fmt.Sprintf("%d–%d", numbers[from], numbers[i]))
		}
	}
	return strings.Join(out, comma)
}
