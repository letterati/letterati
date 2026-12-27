// Package files keeps what is sent along with messages: a row for each file in
// the database, and what is in it in an object storage that speaks S3. None of
// it is ever held in memory as a whole.
package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/letterati/letterati/internal/clock"
	"github.com/letterati/letterati/internal/db/dbq"
	"github.com/letterati/letterati/internal/events"
)

const (
	// KeepUnsent is how long a file waits for a message to be part of.
	KeepUnsent = 24 * time.Hour
	clearEvery = time.Hour
	// partSize is how much of a file is in memory at a time. The protocol
	// allows ten thousand parts, so this is enough for 160 GB.
	partSize = 16 << 20
)

var (
	// ErrTooBig means that a file is bigger than the core takes.
	ErrTooBig = errors.New("the file is too big")
	// ErrStorage means that the storage cannot be reached, or does not do what
	// it is asked.
	ErrStorage = errors.New("the file storage does not work")
	// ErrNone means that there is no such file, or none for whoever asks.
	ErrNone = errors.New("there is no such file")
)

// Options is what a store needs.
type Options struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
	Log   *slog.Logger
	// URL is the storage's, as Parse takes it.
	URL string
	// Max is the size of the biggest file taken, in bytes.
	Max int64
}

// Store takes files in and gives them out.
type Store struct {
	Options
	s3     *minio.Client
	bucket string
	region string
	// ready is set once the bucket is there.
	mu    sync.Mutex
	ready bool
	// open lets one picture be opened at a time: a big one takes a lot of memory.
	open chan struct{}
}

// Parse takes the storage's URL apart:
// http://access-key:secret-key@host:port/bucket?region=us-east-1. It holds a
// secret, so that no error may repeat it.
func Parse(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("not an http:// or https:// URL")
	}
	secret, _ := u.User.Password()
	if u.User.Username() == "" || secret == "" {
		return nil, errors.New("it names no access key and secret key before the host")
	}
	if bucket := strings.Trim(u.Path, "/"); bucket == "" || strings.Contains(bucket, "/") {
		return nil, errors.New("its path is not the name of a bucket")
	}
	return u, nil
}

// New returns a store. It does not ask the storage for anything yet: the core
// runs without it.
func New(o Options) (*Store, error) {
	u, err := Parse(o.URL)
	if err != nil {
		return nil, fmt.Errorf("the storage's URL: %w", err)
	}
	secret, _ := u.User.Password()
	s := &Store{Options: o, bucket: strings.Trim(u.Path, "/"), region: u.Query().Get("region"), open: make(chan struct{}, 1)}
	if s.region == "" {
		s.region = "us-east-1"
	}
	s.s3, err = minio.New(u.Host, &minio.Options{
		Creds: credentials.NewStaticV4(u.User.Username(), secret, ""), Secure: u.Scheme == "https", Region: s.region,
		// Whoever sends a file is waiting, and can try again.
		MaxRetries: 2,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: time.Minute, IdleConnTimeout: time.Minute,
			MaxIdleConnsPerHost: 8, DisableCompression: true,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("the storage's URL: %w", err)
	}
	return s, nil
}

// reach makes the bucket when there is none.
func (s *Store) reach(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	there, err := s.s3.BucketExists(ctx, s.bucket)
	if err == nil && !there {
		err = s.s3.MakeBucket(ctx, s.bucket, minio.MakeBucketOptions{Region: s.region})
		if code := minio.ToErrorResponse(err).Code; code == "BucketAlreadyOwnedByYou" {
			err = nil
		}
	}
	if err != nil {
		return broken(err)
	}
	s.ready = true
	return nil
}

func broken(err error) error { return fmt.Errorf("%w: %w", ErrStorage, err) }

// copied is where the copy for models of a file lies.
func copied(id uuid.UUID) string { return id.String() + ".copy" }

// source remembers why reading what is sent failed, to tell that from what is
// wrong with the storage, and stops where there is more than may be.
type source struct {
	r         io.Reader
	left, got int64
	err       error
}

func (s *source) Read(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.r.Read(p)
	s.got += int64(n)
	if s.left -= int64(n); s.left < 0 {
		n, err = 0, ErrTooBig
	}
	s.err = err
	return n, err
}

// Take keeps a file until a message needs it, for KeepUnsent at least. size is
// how long it is, or -1 when nobody knows yet. An error is ErrTooBig, ErrStorage
// or what r gave.
func (s *Store) Take(ctx context.Context, name string, size int64, r io.Reader) (events.File, error) {
	return s.TakeMoving(ctx, name, size, r, nil)
}

// TakeMoving is Take for a file that moves and is no picture that can be opened here, as
// some stickers are, with a still picture of it, which is then the copy for models and for
// pages to show first. Still may be nil. Where it gives no picture that is small enough for
// a copy, the file has none.
func (s *Store) TakeMoving(ctx context.Context, name string, size int64, r, still io.Reader) (events.File, error) {
	if size > s.Max {
		return events.File{}, ErrTooBig
	}
	if err := s.reach(ctx); err != nil {
		return events.File{}, err
	}
	q := dbq.New(s.Pool)
	row, err := q.InsertFile(ctx, dbq.InsertFileParams{ID: uuid.New(), Name: events.FileName(name), Now: s.Clock.Now()})
	if err != nil {
		return events.File{}, fmt.Errorf("take a file: %w", err)
	}
	done, err := s.take(ctx, row.ID, size, r, still)
	if err == nil {
		row, err = q.FinishFile(ctx, done)
	}
	if err != nil {
		// Run clears the storage of it, now or when a core is there again.
		after, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := q.GiveUpFile(after, done.ID); err != nil {
			s.Log.Error("give up a file", "file", done.ID, "err", err)
		}
		return events.File{}, fmt.Errorf("take file %s: %w", done.ID, err)
	}
	return events.FileOf(row), nil
}

func (s *Store) take(ctx context.Context, id uuid.UUID, size int64, r, still io.Reader) (dbq.FinishFileParams, error) {
	done := dbq.FinishFileParams{ID: id}
	from, sum := &source{r: r, left: s.Max}, sha256.New()
	head := make([]byte, 512) // as many as http.DetectContentType looks at
	n, err := io.ReadFull(from, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(from.err, io.ErrUnexpectedEOF) {
		return done, err
	}
	head = head[:n]
	done.Type = http.DetectContentType(head)
	if from.err != nil { // that was all of it
		size = int64(n)
	}
	info, err := s.s3.PutObject(ctx, s.bucket, id.String(), io.TeeReader(io.MultiReader(bytes.NewReader(head), from), sum), size, minio.PutObjectOptions{PartSize: partSize})
	switch {
	case from.err != nil && !errors.Is(from.err, io.EOF):
		return done, from.err
	case from.err != nil && from.got < size:
		return done, io.ErrUnexpectedEOF // it is shorter than was said
	case err != nil:
		return done, broken(err)
	}
	done.Size, done.Sha256 = info.Size, sum.Sum(nil)
	var p picture
	switch {
	case Picture(done.Type):
		if p, err = s.picture(ctx, id, done); err != nil {
			return done, err
		}
	case still != nil:
		p = frame(still)
	}
	if p.width > 0 {
		done.Width, done.Height = &p.width, &p.height
	}
	if len(p.copy) > 0 {
		done.CopyType, done.CopySize = p.copyType, int32(len(p.copy)) //nolint:gosec // at most maxCopy
		if _, err := s.s3.PutObject(ctx, s.bucket, copied(id), bytes.NewReader(p.copy), int64(len(p.copy)), minio.PutObjectOptions{}); err != nil {
			return done, broken(err)
		}
	}
	return done, nil
}

// Get returns a file that is all there, for the user.
func (s *Store) Get(ctx context.Context, id uuid.UUID) (dbq.File, error) {
	row, err := dbq.New(s.Pool).GetFile(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.State != "ready" && row.State != "kept" {
		return dbq.File{}, ErrNone
	}
	if err != nil {
		return dbq.File{}, fmt.Errorf("file %s: %w", id, err)
	}
	return row, nil
}

// For returns a file by its number for an agent: one that was said in a
// conversation the agent is in.
func (s *Store) For(ctx context.Context, db dbq.DBTX, agent uuid.UUID, number int64) (events.File, error) {
	row, err := dbq.New(db).FileForAgent(ctx, dbq.FileForAgentParams{Number: number, AgentID: agent})
	if errors.Is(err, pgx.ErrNoRows) {
		return events.File{Number: number}, ErrNone
	}
	if err != nil {
		return events.File{}, fmt.Errorf("file %d: %w", number, err)
	}
	return events.FileOf(row), nil
}

// In returns a file by its number that was said in a conversation, for an agent there.
func (s *Store) In(ctx context.Context, db dbq.DBTX, conversation, agent uuid.UUID, number int64) (events.File, error) {
	row, err := dbq.New(db).FileOfConversation(ctx, dbq.FileOfConversationParams{Number: number, ConversationID: conversation, AgentID: agent})
	if errors.Is(err, pgx.ErrNoRows) {
		return events.File{Number: number}, ErrNone
	}
	if err != nil {
		return events.File{}, fmt.Errorf("file %d: %w", number, err)
	}
	return events.FileOf(row), nil
}

// Open reads a file, from anywhere in it. An error in the middle of it is
// ErrStorage too. ErrNone means that somebody took it out of the storage.
func (s *Store) Open(ctx context.Context, id uuid.UUID) (io.ReadSeekCloser, error) {
	o, err := s.object(ctx, id.String())
	if err != nil {
		return nil, err
	}
	return stored{o}, nil
}

type stored struct{ *minio.Object }

func (s stored) Read(p []byte) (int, error) {
	n, err := s.Object.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = broken(err)
	}
	return n, err
}

// OpenCopy reads the copy for models, of a file that has one.
func (s *Store) OpenCopy(ctx context.Context, id uuid.UUID) (io.ReadSeekCloser, error) {
	return s.object(ctx, copied(id))
}

func (s *Store) object(ctx context.Context, key string) (*minio.Object, error) {
	o, err := s.s3.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err == nil {
		// Only this asks the storage for anything.
		if _, err = o.Stat(); err != nil {
			_ = o.Close()
		}
	}
	if minio.ToErrorResponse(err).Code == minio.NoSuchKey {
		return nil, ErrNone
	}
	if err != nil {
		return nil, broken(err)
	}
	return o, nil
}

// Copy is the copy of a picture that a model is shown.
func (s *Store) Copy(ctx context.Context, id uuid.UUID) ([]byte, error) {
	o, err := s.OpenCopy(ctx, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = o.Close() }()
	b, err := io.ReadAll(io.LimitReader(o, maxCopy+1))
	if err == nil && len(b) > maxCopy {
		err = errors.New("the copy of a picture is too big")
	}
	if err != nil {
		return nil, broken(err)
	}
	return b, nil
}

// CopyOnWhite is the copy of a picture as Copy has it, and its type, on white where it lets
// something through. What cannot be opened stays as it is.
func (s *Store) CopyOnWhite(ctx context.Context, id uuid.UUID, kind string) ([]byte, string, error) {
	b, err := s.Copy(ctx, id)
	if err != nil {
		return nil, "", err
	}
	select {
	case s.open <- struct{}{}:
		defer func() { <-s.open }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	if laid := onWhite(b); laid != nil {
		return laid, "image/jpeg", nil
	}
	return b, kind, nil
}

// Run clears away what nobody sent, until ctx ends: files that were taken and
// then not needed, those that did not arrive as a whole, and what a core that
// was killed left of either.
func (s *Store) Run(ctx context.Context) {
	for {
		if err := s.Clear(ctx); err != nil && ctx.Err() == nil {
			s.Log.Error("clear away files that nobody sent; no files can be sent while the storage does not work", "err", err)
		}
		if clock.Sleep(ctx, s.Clock, clearEvery) != nil {
			return
		}
	}
}

// Clear does so once.
func (s *Store) Clear(ctx context.Context) error {
	if err := s.reach(ctx); err != nil {
		return err
	}
	q := dbq.New(s.Pool)
	if err := q.GiveUpFiles(ctx, s.Clock.Now().Add(-KeepUnsent)); err != nil {
		return err
	}
	for {
		gone, err := q.GoneFiles(ctx)
		if err != nil || len(gone) == 0 {
			return err
		}
		for _, id := range gone {
			for _, key := range []string{id.String(), copied(id)} {
				// What came in part goes first: it could still become a whole.
				if err := s.s3.RemoveIncompleteUpload(ctx, s.bucket, key); err != nil {
					return broken(err)
				}
				if err := s.s3.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
					return broken(err)
				}
			}
			if err := q.DeleteFile(ctx, id); err != nil {
				return err
			}
		}
	}
}
