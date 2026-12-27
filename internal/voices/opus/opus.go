// Package opus turns speech as a provider makes it, MP3 or WAV, into the one format in
// which it is kept and sent: Opus in an Ogg file, of one channel. libopus, dr_mp3 and
// dr_wav do that, built for WASI and run in wazero: so the core needs no program beside
// it and no cgo, and a file that is made to do harm fails in there. build/build.sh makes
// opus.wasm anew; BUILDINFO has the versions it was made with, and its hash.
package opus

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

//go:embed opus.wasm
var module []byte

const (
	// MaxInput is the most bytes that speech may have before it is turned into Opus:
	// eight minutes of the biggest MP3 that any provider makes.
	MaxInput = 20 << 20
	// maxSeconds is how long it may be, and bitrate how many bits a second of it gets,
	// which is what messaging platforms use for voice messages.
	maxSeconds = 15 * 60
	bitrate    = 32_000
	// memory is what one instance may have. A minute of speech takes about two seconds.
	memory = 40 << 20

	rate = 48_000
)

// ErrSound means that something is no speech that can be turned into Opus, or too much.
var ErrSound = errors.New("this is no MP3 or WAV that can be turned into Opus")

type engine struct {
	rt       wazero.Runtime
	compiled wazero.CompiledModule
}

// compile happens once in a process, when somebody first speaks.
var compile = sync.OnceValues(func() (*engine, error) {
	ctx := context.Background()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(memory>>16))
	// WASI is given no directories, environment, arguments or real clock below.
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		return nil, err
	}
	compiled, err := rt.CompileModule(ctx, module)
	return &engine{rt, compiled}, err
})

// turn lets one at a time do it: each takes a lot of memory, though not for long.
var turn = make(chan struct{}, 1)

// Encode returns speech as an Ogg file, and how long it is. An error is ErrSound where it
// is about what was given, and that of ctx when it ends before.
func Encode(ctx context.Context, sound []byte) ([]byte, time.Duration, error) {
	if len(sound) == 0 || len(sound) > MaxInput {
		return nil, 0, fmt.Errorf("%w: it has %d bytes", ErrSound, len(sound))
	}
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	e, err := compile()
	if err != nil {
		return nil, 0, fmt.Errorf("prepare the Opus encoder: %w", err)
	}
	p, err := e.packets(ctx, sound)
	if err != nil {
		return nil, 0, err
	}
	return ogg(p), time.Duration(p.samples) * time.Second / rate, nil
}

// packets are what comes out of the encoder.
type packets struct {
	// of has each behind its length in two bytes.
	of []byte
	// skip is how many samples come before the first that counts, and samples how many
	// count.
	skip    uint16
	samples uint32
}

func (e *engine) packets(ctx context.Context, sound []byte) (packets, error) {
	mod, err := e.rt.InstantiateModule(ctx, e.compiled, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
	if err != nil {
		return packets{}, fmt.Errorf("start the Opus encoder: %w", err)
	}
	defer func() { _ = mod.Close(context.WithoutCancel(ctx)) }()
	call := func(name string, args ...uint64) (uint32, error) {
		res, err := mod.ExportedFunction(name).Call(ctx, args...)
		if err != nil { // out of its memory, or of bounds; nobody can act on where
			return 0, fmt.Errorf("%w: the encoder broke off", ErrSound)
		}
		return api.DecodeU32(res[0]), nil
	}
	did := func(name string, args ...uint64) (int32, error) {
		n, err := call(name, args...)
		if code := int32(n); err == nil && code < 0 { //nolint:gosec // it is one
			return 0, fmt.Errorf("%w: %d of build/opusw.c", ErrSound, code)
		}
		return int32(n), err //nolint:gosec // as above
	}
	at, err := call("opusw_alloc", uint64(len(sound)))
	if err != nil {
		return packets{}, err
	}
	if at == 0 || !mod.Memory().Write(at, sound) {
		return packets{}, errors.New("the Opus encoder has no memory")
	}
	if _, err := did("opusw_open", uint64(at), uint64(len(sound)), bitrate); err != nil {
		return packets{}, err
	}
	for more, seconds := int32(1), 0; more > 0; seconds++ {
		if seconds > maxSeconds {
			return packets{}, fmt.Errorf("%w: it is too long", ErrSound)
		}
		if ctx.Err() != nil {
			return packets{}, ctx.Err()
		}
		if more, err = did("opusw_more"); err != nil {
			return packets{}, err
		}
	}
	info, err := call("opusw_info")
	if err != nil {
		return packets{}, err
	}
	from, err := call("opusw_packets")
	if err != nil {
		return packets{}, err
	}
	var is [3]uint32
	for i := range is {
		is[i], _ = mod.Memory().ReadUint32Le(info + uint32(4*i)) //nolint:gosec // three of them
	}
	of, there := mod.Memory().Read(from, is[0])
	if !there || is[1] > rate {
		return packets{}, errors.New("the Opus encoder says what cannot be")
	}
	return packets{of: bytes.Clone(of), skip: uint16(is[1]), samples: is[2]}, nil //nolint:gosec // at most rate
}

// ogg puts packets into an Ogg file (RFC 3533 and RFC 7845).
func ogg(p packets) []byte {
	const (
		frame = 960 // samples of a packet
		first = 2
		last  = 4
	)
	out := make([]byte, 0, len(p.of)+len(p.of)/50+200)
	var number uint32
	page := func(kind byte, granule uint64, lacing, body []byte) {
		at := len(out)
		out = append(out, "OggS\x00"...)
		out = append(out, kind)
		out = binary.LittleEndian.AppendUint64(out, granule)
		out = append(out, "ltrt"...) // the number of the stream, of which there is one
		out = binary.LittleEndian.AppendUint32(out, number)
		out = append(out, 0, 0, 0, 0, byte(len(lacing))) //nolint:gosec // at most 255, see below
		out = append(append(out, lacing...), body...)
		binary.LittleEndian.PutUint32(out[at+22:], checksum(out[at:]))
		number++
	}
	head := append([]byte("OpusHead"), 1, 1) // the version, and one channel
	head = binary.LittleEndian.AppendUint16(head, p.skip)
	head = binary.LittleEndian.AppendUint32(head, rate)
	head = append(head, 0, 0, 0)
	page(first, 0, []byte{byte(len(head))}, head) //nolint:gosec // 19
	tags := []byte("OpusTags\x09\x00\x00\x00Letterati\x00\x00\x00\x00")
	page(0, 0, []byte{byte(len(tags))}, tags) //nolint:gosec // 25

	var lacing, body []byte
	var at uint64
	end := uint64(p.skip) + uint64(p.samples)
	for i := 0; i < len(p.of); {
		n := int(binary.LittleEndian.Uint16(p.of[i:]))
		body = append(body, p.of[i+2:i+2+n]...)
		i, at = i+2+n, at+frame
		for ; n >= 255; n -= 255 {
			lacing = append(lacing, 255)
		}
		lacing = append(lacing, byte(n)) //nolint:gosec // less than 255
		// A page a second, or before it has more pieces than it can: a packet has six at most.
		if over := i == len(p.of); over || at%rate == 0 || len(lacing) > 255-6 {
			kind := byte(0)
			if over {
				kind = last
			}
			page(kind, min(at, end), lacing, body)
			lacing, body = lacing[:0], body[:0]
		}
	}
	return out
}

var table = sync.OnceValue(func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24 //nolint:gosec // below 256
		for range 8 {
			if r&(1<<31) != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return t
})

// checksum is Ogg's own, which hash/crc32 does not have: it goes from the other end.
func checksum(page []byte) (sum uint32) {
	t := table()
	for _, b := range page {
		sum = sum<<8 ^ t[byte(sum>>24)^b]
	}
	return sum
}
