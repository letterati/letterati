// Package wire asks a messaging platform something over HTTP, for the adapters
// of internal/im. Platforms have secrets in their addresses, and Go's HTTP
// client puts the address into its errors: no error leaves here with either.
package wire

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
)

// Client returns a client to ask with. The proxy settings of the environment
// apply.
func Client() *http.Client {
	return &http.Client{
		Transport: http.DefaultTransport.(*http.Transport).Clone(),
		// Another address would be told the first one, and the secret in it.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Unheard is an error before the platform could be asked at all, or before it had
// all of a Form. After any other it may have been asked.
type Unheard struct{ error }

func (u Unheard) Unwrap() error { return u.error }

// Never makes an error one of a platform that was not asked.
func Never(err error) error { return Unheard{err} }

// Answer is what came back.
type Answer struct {
	Code   int
	Status string // the code in words
	Header http.Header
	Body   []byte
	// Size is how long a file is that Load reads, or -1.
	Size int64
}

// Ask sends a request and reads the answer, at most so many bytes of it.
func Ask(client *http.Client, req *http.Request, most int64, secrets ...string) (*Answer, error) {
	res, err := do(client, req, secrets...) //nolint:bodyclose // whoever reads it closes it
	if err != nil {
		return nil, err
	}
	return read(res, most, secrets...)
}

// Load asks for a file. When the answer is one, with 200 for its code, it is read
// from the reader as it comes, and Body is empty; the reader is nil after any
// other answer. No error of the reader's has a secret in it either.
func Load(client *http.Client, req *http.Request, most int64, secrets ...string) (*Answer, io.ReadCloser, error) {
	res, err := do(client, req, secrets...) //nolint:bodyclose // whoever reads it closes it
	if err != nil {
		return nil, nil, err
	}
	if res.StatusCode != http.StatusOK {
		answer, err := read(res, most, secrets...)
		return answer, nil, err
	}
	return &Answer{Code: res.StatusCode, Status: res.Status, Header: res.Header, Size: res.ContentLength}, file{res.Body, secrets}, nil
}

type file struct {
	io.ReadCloser
	secrets []string
}

func (f file) Read(p []byte) (int, error) {
	n, err := f.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = Bare(err, f.secrets...)
	}
	return n, err
}

func do(client *http.Client, req *http.Request, secrets ...string) (*http.Response, error) {
	// The client asks for a second connection only when it knows that nothing was
	// taken over the first, such as an old one that the platform had closed.
	connected := false
	//nolint:gosec // the address is an adapter's own, or the owner's
	res, err := client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GetConn: func(string) { connected = false },
		GotConn: func(httptrace.GotConnInfo) { connected = true },
	})))
	if err != nil {
		if form, ok := req.Body.(*body); ok && form.left.Load() > 0 {
			connected = false // nobody can do anything with a part of it
		}
		if err = Bare(err, secrets...); !connected {
			return nil, Never(err)
		}
		return nil, err
	}
	return res, nil
}

func read(res *http.Response, most int64, secrets ...string) (*Answer, error) {
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, most))
	if err != nil {
		return nil, Bare(err, secrets...)
	}
	return &Answer{Code: res.StatusCode, Status: res.Status, Header: res.Header, Body: raw}, nil
}

// Form is what a browser sends from a page with some fields and a file.
type Form struct {
	Fields map[string]string
	// File is the field that has the file, and Name what the file is called.
	File, Name string
	Size       int64
	Open       func(context.Context) (io.ReadCloser, error)
}

// body is a form on its way. left is how much of it nobody has read yet.
type body struct {
	io.Reader
	io.Closer
	left atomic.Int64
}

func (b *body) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.left.Add(-int64(n))
	return n, err
}

// Post is the request that sends a form to an address. The file is read while it
// is sent. Its errors are Unheard.
func (f Form) Post(ctx context.Context, address string) (*http.Request, error) {
	var around bytes.Buffer
	form := multipart.NewWriter(&around)
	for name, value := range f.Fields {
		_ = form.WriteField(name, value) // into memory
	}
	_, _ = form.CreateFormFile(f.File, f.Name)
	head := around.Len()
	_ = form.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, nil)
	if err != nil {
		return nil, Never(errors.New("the address is not valid"))
	}
	from, err := f.Open(ctx)
	if err != nil {
		return nil, Never(err)
	}
	all := around.Bytes()
	b := &body{Reader: io.MultiReader(bytes.NewReader(all[:head]), io.LimitReader(from, f.Size), bytes.NewReader(all[head:])), Closer: from}
	req.ContentLength = int64(len(all)) + f.Size
	b.left.Store(req.ContentLength)
	req.Body = b
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req, nil
}

// Bare is an error of the HTTP client's without the address it asked and without
// the secrets. What is within may still tell of them, so it is only text from
// here on, but for whether the caller gave up.
func Bare(err error, secrets ...string) error {
	if e, ok := errors.AsType[*url.Error](err); ok {
		err = e.Err
	}
	for _, known := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, known) {
			return known
		}
	}
	return errors.New(Hide(err.Error(), secrets...))
}

// Hide takes secrets out of what a platform or a library said.
func Hide(text string, secrets ...string) string {
	for _, s := range secrets {
		for _, written := range []string{s, url.PathEscape(s), url.QueryEscape(s)} {
			if written != "" {
				text = strings.ReplaceAll(text, written, "…")
			}
		}
	}
	return text
}
