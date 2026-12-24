// Package wire asks a messaging platform something over HTTP, for the adapters
// of internal/im. Platforms have secrets in their addresses, and Go's HTTP
// client puts the address into its errors: no error leaves here with either.
package wire

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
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

// Unheard is an error before the platform could be asked at all. After any other
// it may have been.
type Unheard struct{ error }

func (u Unheard) Unwrap() error { return u.error }

// Never makes an error one of a platform that was not asked.
func Never(err error) error { return Unheard{err} }

// Ask sends a request and reads the answer, at most so many bytes of it. The
// response is only for what it says besides: its body has been read.
func Ask(client *http.Client, req *http.Request, most int64, secrets ...string) (*http.Response, []byte, error) {
	// The client asks for a second connection only when it knows that nothing was
	// taken over the first, such as an old one that the platform had closed.
	connected := false
	res, err := client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GetConn: func(string) { connected = false },
		GotConn: func(httptrace.GotConnInfo) { connected = true },
	})))
	if err != nil {
		if err = Bare(err, secrets...); !connected {
			return nil, nil, Never(err)
		}
		return nil, nil, err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, most))
	if err != nil {
		return nil, nil, Bare(err, secrets...)
	}
	return res, raw, nil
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
