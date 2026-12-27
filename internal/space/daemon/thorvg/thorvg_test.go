package thorvg

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name) //nolint:gosec // a fixture
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func gzipped(t *testing.T, doc []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	if _, err := zw.Write(doc); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestModule: what goes to every machine is what build/build.sh made, by its hash.
func TestModule(t *testing.T) {
	info, err := os.ReadFile("BUILDINFO")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(module)
	if !strings.Contains(string(info), "\nsha256 "+hex.EncodeToString(sum[:])+"\n") {
		t.Error("thorvg.wasm is not the one BUILDINFO speaks of: run build/build.sh")
	}
}

// TestHarm: a file that is made to do harm fails in the sandbox, in time and by its
// reason, and the next one is drawn as ever.
func TestHarm(t *testing.T) {
	good := fixture(t, "spin.tgs")
	want, _, err := Frames(t.Context(), good, 2)
	if err != nil {
		t.Fatal(err)
	}
	// So many groups within each other run over the end of the guest's stack.
	const deep = 50_000
	nested := `{"v":"5.5.2","fr":60,"ip":0,"op":180,"w":512,"h":512,"layers":[{"ty":4,"ind":1,"ks":{},"ip":0,"op":180,"st":0,"shapes":[` +
		strings.Repeat(`{"ty":"gr","it":[`, deep) + `{"ty":"rc","d":1,"s":{"a":0,"k":[100,100]},"p":{"a":0,"k":[0,0]},"r":{"a":0,"k":0}}` +
		strings.Repeat(`]}`, deep) + `]}]}`
	for _, c := range []struct {
		name, reason string
		tgs          []byte
	}{
		{"no gzip", FailInput, []byte("words")},
		{"a gzip bomb", FailOversize, gzipped(t, make([]byte, 64<<20))},
		{"no Lottie", FailRejected, gzipped(t, []byte(`{}`))},
		{"a composition within itself", FailTimeout, fixture(t, "cycle.tgs")},
		{"a deep one", FailTrap, gzipped(t, []byte(nested))},
	} {
		began := time.Now()
		_, _, err := Frames(t.Context(), c.tgs, 5)
		var failed *Error
		if !errors.As(err, &failed) || failed.Reason != c.reason || time.Since(began) > 2*Timeout {
			t.Errorf("%s: %v after %v", c.name, err, time.Since(began))
		}
		got, _, err := Frames(t.Context(), good, 2)
		if err != nil || !bytes.Equal(got[1].Pix, want[1].Pix) {
			t.Errorf("after %s: %v", c.name, err)
		}
	}
}

// TestEach: all frames come, in their order, from more than one instance, and one that
// would play for ages is refused and not counted out.
func TestEach(t *testing.T) {
	spin := fixture(t, "spin.tgs")
	var red []uint8 // the square turns from blue to orange
	info, err := Each(t.Context(), spin, 10, func(img *image.NRGBA) error {
		red = append(red, img.NRGBAAt(Side/2, Side/2).R)
		return nil
	})
	if err != nil || info.Duration != 3 || len(red) != 30 || red[0] > 80 || red[29] < 200 {
		t.Fatalf("%v of %+v, %v", red, info, err)
	}
	for i := 1; i < len(red); i++ {
		if red[i] < red[i-1] {
			t.Errorf("frame %d is not where it belongs: %v", i, red)
		}
	}
	doc, err := inflate(spin)
	if err != nil {
		t.Fatal(err)
	}
	endless := gzipped(t, bytes.Replace(doc, []byte(`"op":180,"w"`), []byte(`"op":1e15,"w"`), 1))
	var failed *Error
	if _, err := Each(t.Context(), endless, 30, func(*image.NRGBA) error { return nil }); !errors.As(err, &failed) || failed.Reason != FailTooLong {
		t.Errorf("endless: %v", err)
	}
}
