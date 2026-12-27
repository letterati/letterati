// Package thorvg draws the frames of animated stickers (.tgs, which is gzipped Lottie
// JSON) for `letterati sticker`, with ThorVG built for WASI and run in wazero. So the
// daemon stays one static binary without cgo, and a file that is made to do harm fails
// in there. Nothing but this package knows of wazero. build/build.sh makes thorvg.wasm
// anew; BUILDINFO has the versions it was made with, and its hash.
package thorvg

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

//go:embed thorvg.wasm
var module []byte

// Side is the size of every frame: Side×Side, the sticker fitted inside and
// centered on a transparent canvas.
const Side = 512

// The limits of one instance. Of the stickers that were tried none needed more than
// 5.6 MiB, or half a second for five frames; a .tgs has 64 KB at most, and the JSON in
// them had up to 425 KB.
const (
	MemoryLimit = 32 << 20
	Timeout     = 3 * time.Second
	// MaxDocument is the most that a .tgs may become when it is unpacked, which
	// happens out here: gzip can make a thousand times as much of it.
	MaxDocument = 2 << 20
	// Batch is how many frames one instance draws. Then comes another, with a
	// Timeout of its own.
	Batch = 10
	// MaxFrames is the most frames one render draws.
	MaxFrames = 300
	// maxOutput is how much of the guest's stdout and stderr is kept.
	maxOutput = 4 << 10
)

// Why a render failed.
const (
	// FailInput: not gzip; the host refused it before the guest saw it.
	FailInput = "input"
	// FailOversize: it inflates past MaxDocument.
	FailOversize = "oversize"
	// FailRejected: ThorVG returned an error code, such as a document it
	// cannot load.
	FailRejected = "rejected"
	// FailTrap: the guest trapped: out of bounds, out of memory, a stack
	// overflow. ThorVG does not always check malloc, so running out of
	// memory traps rather than returning an error.
	FailTrap = "trap"
	// FailTimeout: an instance ran past Timeout and was closed.
	FailTimeout = "timeout"
	// FailTooLong: it would take more than MaxFrames frames.
	FailTooLong = "too_long"
	// FailUnavailable: the module did not compile.
	FailUnavailable = "unavailable"
)

// Error is a failed render. Phase is where it stopped: instantiate, load,
// or frame N.
type Error struct {
	Reason string
	Phase  string
	Err    error
	// Output is the start of what the guest wrote to stdout and stderr.
	Output string
}

func (e *Error) Error() string {
	s := "thorvg: " + e.Reason
	if e.Phase != "" {
		s += " in " + e.Phase
	}
	if e.Err != nil {
		s += ": " + firstLine(e.Err.Error())
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// Info is what an animation says of itself.
type Info struct {
	// Frames is how many frames it has, Duration how long it plays in
	// seconds.
	Frames   float64
	Duration float64
	// Width and Height are its own size.
	Width, Height float64
}

// engine is the runtime and the module compiled in it, once per process.
type engine struct {
	rt       wazero.Runtime
	compiled wazero.CompiledModule
}

var compile = sync.OnceValues(func() (*engine, error) {
	ctx := context.Background()
	// 64 KiB pages. A memory.grow past the cap fails inside the guest. The
	// compiler where wazero has one, the interpreter elsewhere.
	cfg := wazero.NewRuntimeConfig().WithMemoryLimitPages(MemoryLimit >> 16).WithCloseOnContextDone(true)
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	// The only host module: WASI preview 1, given no directories,
	// environment, arguments or real clock below.
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return nil, err
	}
	compiled, err := rt.CompileModule(ctx, module)
	if err != nil {
		return nil, err
	}
	for _, f := range compiled.ImportedFunctions() {
		if mod, name, _ := f.Import(); mod != wasi_snapshot_preview1.ModuleName {
			return nil, fmt.Errorf("thorvg: unexpected import %s.%s", mod, name)
		}
	}
	return &engine{rt: rt, compiled: compiled}, nil
})

// Frames draws n frames spread evenly over the animation: at 0, T/n,
// 2T/n … of its T frames. A sticker loops, so the last would be the first
// again. A failure is an *Error, except that a canceled ctx returns ctx's
// error.
func Frames(ctx context.Context, tgs []byte, n int) ([]*image.NRGBA, Info, error) {
	var out []*image.NRGBA
	info, err := render(ctx, tgs, func(info Info) []float64 {
		at := make([]float64, n)
		for i := range at {
			at[i] = info.Frames * float64(i) / float64(n)
		}
		return at
	}, func(img *image.NRGBA) error {
		out = append(out, img)
		return nil
	})
	if err != nil {
		return nil, info, err
	}
	return out, info, nil
}

// Each draws the animation at fps frames a second from start to end,
// handing each frame to fn, which may keep it. An error from fn is
// returned as it is.
func Each(ctx context.Context, tgs []byte, fps float64, fn func(*image.NRGBA) error) (Info, error) {
	return render(ctx, tgs, func(info Info) []float64 {
		if !(info.Duration > 0) || math.IsInf(info.Duration, 0) || !(fps > 0) {
			return []float64{0}
		}
		frames := math.Ceil(info.Duration*fps - 1e-9)
		if frames > MaxFrames {
			// Too many; render refuses it.
			return make([]float64, MaxFrames+1)
		}
		n := int(frames)
		at := make([]float64, max(n, 1))
		for i := range at {
			at[i] = info.Frames * float64(i) / fps / info.Duration
		}
		return at
	}, fn)
}

// hostError is an error of fn's, not of the render.
type hostError struct{ err error }

func (h hostError) Error() string { return h.err.Error() }

// render inflates a .tgs and draws the frames that positions picks, Batch at a time, each
// batch in an instance of its own, since the limits are those of one.
func render(ctx context.Context, tgs []byte, positions func(Info) []float64, fn func(*image.NRGBA) error) (Info, error) {
	doc, err := inflate(tgs)
	if err != nil {
		return Info{}, err
	}
	e, err := compile()
	if err != nil {
		return Info{}, &Error{Reason: FailUnavailable, Err: err}
	}
	var (
		info Info
		at   []float64
		done int
	)
	for first := true; first || done < len(at); first = false {
		err := e.instance(ctx, doc, func(in *instance) error {
			if first {
				info = in.info
				at = positions(info)
				if len(at) > MaxFrames {
					return &Error{Reason: FailTooLong, Err: fmt.Errorf("%d frames, at most %d", len(at), MaxFrames)}
				}
			}
			for end := min(done+Batch, len(at)); done < end; done++ {
				img, err := in.frame(done, at[done])
				if err != nil {
					return err
				}
				if err := fn(img); err != nil {
					return hostError{err}
				}
			}
			return nil
		})
		if err != nil {
			var h hostError
			if errors.As(err, &h) {
				return info, h.err
			}
			return info, err
		}
	}
	return info, nil
}

// inflate gunzips a .tgs, refusing one that inflates past MaxDocument.
func inflate(tgs []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(tgs))
	if err != nil {
		return nil, &Error{Reason: FailInput, Err: err}
	}
	doc, err := io.ReadAll(io.LimitReader(zr, MaxDocument+1))
	if err != nil {
		return nil, &Error{Reason: FailInput, Err: err}
	}
	if len(doc) > MaxDocument {
		return nil, &Error{Reason: FailOversize, Err: fmt.Errorf("inflates past %d bytes", MaxDocument)}
	}
	return doc, nil
}

// The wrapper's error codes (build/tvgw.cpp).
var codes = map[int32]string{
	-1: "init", -2: "alloc", -3: "load", -4: "size", -5: "state", -6: "frame", -7: "draw",
}

type code int32

func (c code) Error() string {
	if s, ok := codes[int32(c)]; ok {
		return "tvgw " + s
	}
	return fmt.Sprintf("tvgw %d", int32(c))
}

// instance is one module instance with the document loaded.
type instance struct {
	ctx   context.Context
	mod   api.Module
	info  Info
	phase string
	fail  func(error) error
}

// instance runs use on a fresh instance with the document loaded, within
// Timeout. Errors come back as *Error, or the parent's ctx error.
func (e *engine) instance(parent context.Context, doc []byte, use func(*instance) error) error {
	ctx, cancel := context.WithTimeout(parent, Timeout)
	defer cancel()
	ctx = experimental.WithMemoryAllocator(ctx, allocator())

	out := &capped{}
	// No name, so instances can run side by side; no directories,
	// environment or arguments; wazero's clock is a fake one by default.
	cfg := wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize").WithStdout(out).WithStderr(out)
	in := &instance{ctx: ctx, phase: "instantiate"}
	in.fail = func(err error) error {
		if parent.Err() != nil {
			return parent.Err()
		}
		var already *Error
		if errors.As(err, &already) {
			return err
		}
		reason := FailTrap
		var c code
		switch {
		case errors.As(err, &c):
			reason = FailRejected
		case ctx.Err() != nil:
			reason = FailTimeout
		}
		var exit *sys.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == sys.ExitCodeDeadlineExceeded {
			reason = FailTimeout
		}
		return &Error{Reason: reason, Phase: in.phase, Err: err, Output: out.String()}
	}

	mod, err := e.rt.InstantiateModule(ctx, e.compiled, cfg)
	if err != nil {
		return in.fail(err)
	}
	// Closing frees the guest's memory; a timeout only marks the instance
	// closed, so this runs after the guest has stopped.
	defer func() { _ = mod.Close(context.Background()) }()
	in.mod = mod

	in.phase = "load"
	ptr, err := in.call("tvgw_alloc", uint64(len(doc)))
	if err != nil {
		return in.fail(err)
	}
	if ptr == 0 {
		return in.fail(code(-2))
	}
	mem := mod.Memory()
	if !mem.Write(api.DecodeU32(ptr), doc) {
		return in.fail(errors.New("the document does not fit in guest memory"))
	}
	rc, err := in.call("tvgw_load", ptr, uint64(len(doc)))
	if err != nil {
		return in.fail(err)
	}
	if c := api.DecodeI32(rc); c != 0 {
		return in.fail(code(c))
	}
	p, err := in.call("tvgw_info")
	if err != nil {
		return in.fail(err)
	}
	// info[0] total frames, [1] duration, [2..3] width and height.
	var v [4]float64
	for i := range v {
		f, ok := mem.ReadFloat32Le(api.DecodeU32(p) + uint32(4*i))
		if !ok {
			return in.fail(errors.New("info out of range"))
		}
		v[i] = float64(f)
	}
	in.info = Info{Frames: v[0], Duration: v[1], Width: v[2], Height: v[3]}
	if err := use(in); err != nil {
		var h hostError
		if errors.As(err, &h) {
			return err
		}
		return in.fail(err)
	}
	return nil
}

func (in *instance) call(fn string, args ...uint64) (uint64, error) {
	f := in.mod.ExportedFunction(fn)
	if f == nil {
		return 0, fmt.Errorf("no export %s", fn)
	}
	res, err := f.Call(in.ctx, args...)
	if err != nil || len(res) == 0 {
		return 0, err
	}
	return res[0], nil
}

// frame draws frame no; i counts the frames of the render.
func (in *instance) frame(i int, no float64) (*image.NRGBA, error) {
	in.phase = fmt.Sprintf("frame %d", i)
	if math.IsNaN(no) || math.IsInf(no, 0) {
		no = 0
	}
	rc, err := in.call("tvgw_render", api.EncodeF32(float32(no)), Side, Side)
	if err != nil {
		return nil, err
	}
	if c := api.DecodeI32(rc); c != 0 {
		return nil, code(c)
	}
	px, err := in.call("tvgw_pixels")
	if err != nil {
		return nil, err
	}
	// Straight-alpha RGBA, which is NRGBA.
	buf, ok := in.mod.Memory().Read(api.DecodeU32(px), Side*Side*4)
	if !ok {
		return nil, errors.New("pixels out of range")
	}
	img := image.NewNRGBA(image.Rect(0, 0, Side, Side))
	copy(img.Pix, buf)
	return img, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// capped keeps the first maxOutput bytes the guest writes.
type capped struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := maxOutput - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (c *capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}
