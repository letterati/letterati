// Package tests3 gives each test a bucket of its own on an object storage, the
// way testpg gives each a database.
//
// Tests that need it read the storage's URL from LETTERATI_TEST_S3_URL and fail
// when it is missing; `go test -short` skips them explicitly.
package tests3

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/files"
)

// EnvURL names the environment variable: http://<access key>:<secret key>@<host>.
const EnvURL = "LETTERATI_TEST_S3_URL"

// Bucket is one test's. It is not there before something makes it, as after an
// installation.
type Bucket struct {
	*minio.Client
	Name string
	// URL is as internal/files takes it.
	URL string
}

// New names a bucket and removes it, with all that is in it, when the test ends.
func New(t testing.TB) Bucket {
	t.Helper()
	if testing.Short() {
		t.Skip("needs the test object storage; skipped with -short")
	}
	raw := os.Getenv(EnvURL)
	if raw == "" {
		t.Fatalf("%s is not set; run the tests with `mise run test` or with -short", EnvURL)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", EnvURL, err)
	}
	secret, _ := u.User.Password()
	c, err := minio.New(u.Host, &minio.Options{Creds: credentials.NewStaticV4(u.User.Username(), secret, ""), Secure: u.Scheme == "https", Region: "us-east-1"})
	if err != nil {
		t.Fatalf("%s: %v", EnvURL, err)
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	b := Bucket{Client: c, Name: "test-" + hex.EncodeToString(suffix)}
	u.Path = "/" + b.Name
	b.URL = u.String()
	t.Cleanup(func() {
		ctx := context.Background()
		if there, err := c.BucketExists(ctx, b.Name); err != nil || !there {
			return
		}
		for o := range c.ListObjects(ctx, b.Name, minio.ListObjectsOptions{Recursive: true}) {
			if o.Err != nil {
				t.Errorf("clear the test bucket: %v", o.Err)
				return
			}
			_ = c.RemoveObject(ctx, b.Name, o.Key, minio.RemoveObjectOptions{})
		}
		for o := range c.ListIncompleteUploads(ctx, b.Name, "", true) {
			_ = c.RemoveIncompleteUpload(ctx, b.Name, o.Key)
		}
		if err := c.RemoveBucket(ctx, b.Name); err != nil {
			t.Errorf("remove the test bucket: %v", err)
		}
	})
	return b
}

// Files is a store with a bucket of its own, which takes files of up to most
// bytes.
func Files(t testing.TB, pool *pgxpool.Pool, c clock.Clock, most int64) (*files.Store, Bucket) {
	t.Helper()
	b := New(t)
	s, err := files.New(files.Options{Pool: pool, Clock: c, Log: slog.New(slog.DiscardHandler), URL: b.URL, Max: most})
	if err != nil {
		t.Fatal(err)
	}
	return s, b
}

// PNG draws a picture of one colour.
func PNG(w, h int) []byte {
	m := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.RGBA{R: 40, G: 90, B: 160, A: 255}})
	var b bytes.Buffer
	_ = png.Encode(&b, m) // into memory
	return b.Bytes()
}
