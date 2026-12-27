package opus

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// TestModule: what speaks is what build/build.sh made, by its hash.
func TestModule(t *testing.T) {
	info, err := os.ReadFile("BUILDINFO")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(module)
	if !strings.Contains(string(info), "\nsha256 "+hex.EncodeToString(sum[:])+"\n") {
		t.Error("opus.wasm is not the one BUILDINFO speaks of: run build/build.sh")
	}
}

// wave is silence as a WAV file, as Gemini answers with: 16-bit samples of one channel.
func wave(length time.Duration) []byte {
	const rate, sample = 24_000, 2
	size := uint32(length.Seconds() * rate * sample)
	b := binary.LittleEndian.AppendUint32([]byte("RIFF"), 36+size)
	b = binary.LittleEndian.AppendUint32(append(b, "WAVEfmt "...), 16)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint32(b, rate)
	b = binary.LittleEndian.AppendUint32(b, rate*sample)
	b = binary.LittleEndian.AppendUint16(b, sample)
	b = binary.LittleEndian.AppendUint16(b, 8*sample)
	b = binary.LittleEndian.AppendUint32(append(b, "data"...), size)
	return append(b, make([]byte, size)...)
}

// TestEncode: both formats come out as Ogg files that are whole and as long as they were.
func TestEncode(t *testing.T) {
	mp3, err := os.ReadFile("testdata/tone.mp3")
	if err != nil {
		t.Fatal(err)
	}
	for name, sound := range map[string][]byte{"MP3": mp3, "WAV": wave(1500 * time.Millisecond)} {
		file, length, err := Encode(t.Context(), sound)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := map[string]time.Duration{"MP3": time.Second, "WAV": 1500 * time.Millisecond}[name]
		if length < want || length > want+60*time.Millisecond { // an MP3 ends with a whole frame
			t.Errorf("%s: %v long, want %v", name, length, want)
		}
		pages, last := bytes.Split(file, []byte("OggS"))[1:], uint64(0)
		for i, p := range pages {
			page := append([]byte("OggS"), p...)
			sum := binary.LittleEndian.Uint32(page[22:])
			clear(page[22:26])
			if checksum(page) != sum || binary.LittleEndian.Uint32(page[18:]) != uint32(i) {
				t.Errorf("%s: page %d is broken", name, i)
			}
			last = binary.LittleEndian.Uint64(page[6:])
		}
		skip := binary.LittleEndian.Uint16(file[bytes.Index(file, []byte("OpusHead"))+10:])
		if got := time.Duration(last-uint64(skip)) * time.Second / rate; got != length || !bytes.Contains(file, []byte("OpusTags")) {
			t.Errorf("%s: %v by its last page, want %v", name, got, length)
		}
	}
}

// TestHarm: what is no speech is refused, and the next that is one is taken.
func TestHarm(t *testing.T) {
	good := wave(100 * time.Millisecond)
	for name, sound := range map[string][]byte{
		"nothing": nil, "words": []byte("not found"), "no samples": wave(0), "zeros": make([]byte, 1<<20),
		"a header alone": good[:20],
	} {
		if _, _, err := Encode(t.Context(), sound); !errors.Is(err, ErrSound) {
			t.Errorf("%s: %v", name, err)
		}
		if _, _, err := Encode(t.Context(), good); err != nil {
			t.Errorf("after %s: %v", name, err)
		}
	}
}
