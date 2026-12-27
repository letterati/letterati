package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/letterati/letterati/internal/im/wire"
)

const (
	// pingEvery is how often Lark wants to hear of us, where it does not say, and
	// pingAtMost what it can say at most: the line may be dead for twice as long
	// before that is noticed.
	pingEvery  = 2 * time.Minute
	pingAtMost = 10 * time.Minute
	// maxFrame is how many bytes a frame may have, and an event in several.
	maxFrame = 4 << 20

	// These codes come instead of a socket: trouble of Lark's own, and that the
	// app has as many as it may.
	socketTrouble = 1000040343
	socketsFull   = 1000040350
)

// tuning is what Lark wants of a socket. It says so at first, and may again later.
type tuning struct {
	PingInterval int `json:"PingInterval"`
}

func (t tuning) every() time.Duration {
	if t.PingInterval <= 0 {
		return pingEvery
	}
	return min(time.Duration(t.PingInterval)*time.Second, pingAtMost)
}

// socket is a line that events come over.
type socket struct {
	conn    *websocket.Conn
	service int64
	every   time.Duration
	// hidden is what no error may tell of its address, which lets in whoever
	// knows it.
	hidden []string
}

// dial asks for the address of a socket, and opens it.
func (l *Lark) dial(ctx context.Context, a *app) (*socket, error) {
	var got struct {
		Data struct {
			URL    string `json:"URL"`
			Client tuning `json:"ClientConfig"`
		} `json:"data"`
	}
	err := l.ask(ctx, http.MethodPost, a.Brand.open(), "/callback/ws/endpoint", "", map[string]string{"AppID": a.id, "AppSecret": a.Secret}, &got, a.Secret)
	if err != nil {
		return nil, trouble(err)
	}
	at, err := url.Parse(got.Data.URL)
	if err != nil || at.Host == "" {
		return nil, errors.New("lark: the address of the socket is not valid")
	}
	s := &socket{every: got.Data.Client.every(), hidden: []string{got.Data.URL, at.RawQuery}}
	for _, values := range at.Query() {
		for _, v := range values {
			// What is short is a number, and no secret.
			if len(v) >= 8 {
				s.hidden = append(s.hidden, v)
			}
		}
	}
	s.service, _ = strconv.ParseInt(at.Query().Get("service_id"), 10, 32)
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	//nolint:bodyclose // it has none any more
	conn, res, err := websocket.Dial(ctx, got.Data.URL, &websocket.DialOptions{HTTPClient: l.http})
	if err != nil {
		if res != nil && res.Header.Get("Handshake-Status") != "" {
			r := &refusal{Status: res.StatusCode, Msg: wire.Hide(res.Header.Get("Handshake-Msg"), s.hidden...)}
			// The second is more exact, where there is one.
			for _, name := range []string{"Handshake-Status", "Handshake-Autherrcode"} {
				if n, err := strconv.Atoi(res.Header.Get(name)); err == nil {
					r.Code = n
				}
			}
			if r.Code == socketsFull {
				return nil, trouble(r)
			}
			// The app and its secret were good a moment ago, so another ticket may be.
			return nil, r
		}
		return nil, s.bare(err)
	}
	conn.SetReadLimit(maxFrame)
	s.conn = conn
	return s, nil
}

// bare is an error without what is hidden. That the caller has given up can still be
// told from it, so that a stop does not look like a fault.
func (s *socket) bare(err error) error {
	return fmt.Errorf("lark: the socket: %w", wire.Bare(err, s.hidden...))
}

func (s *socket) read(ctx context.Context) (frame, error) {
	for {
		kind, raw, err := s.conn.Read(ctx)
		if err != nil {
			return frame{}, s.bare(err)
		}
		// What cannot be read is not for us, and would not be better another time.
		if f, ok := parse(raw); ok && kind == websocket.MessageBinary {
			return f, nil
		}
	}
}

func (s *socket) write(ctx context.Context, raw []byte) error {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	if err := s.conn.Write(ctx, websocket.MessageBinary, raw); err != nil {
		return s.bare(err)
	}
	return nil
}

func (s *socket) ping(ctx context.Context) error {
	var b []byte
	for _, f := range []struct {
		num   protowire.Number
		value int64
	}{{seqID, 0}, {logID, 0}, {service, s.service}, {method, control}} {
		b = protowire.AppendVarint(protowire.AppendTag(b, f.num, protowire.VarintType), uint64(f.value)) //nolint:gosec // as protobuf has it
	}
	return s.write(ctx, header(b, "type", "ping"))
}

// answer says that a frame has been dealt with. Until then Lark sends it again.
func (s *socket) answer(ctx context.Context, f frame) error {
	b := header(f.rest, "biz_rt", "0")
	b = protowire.AppendTag(b, payload, protowire.BytesType)
	b = protowire.AppendString(b, `{"code":200,"headers":null,"data":null}`)
	return s.write(ctx, b)
}

// The fields of the one message there is on the socket, and of its headers.
const (
	seqID   protowire.Number = 1
	logID   protowire.Number = 2
	service protowire.Number = 3
	method  protowire.Number = 4
	headers protowire.Number = 5
	payload protowire.Number = 8

	key   protowire.Number = 1
	value protowire.Number = 2

	// control and data are methods.
	control = 0
	data    = 1
)

// frame is that message.
type frame struct {
	method  uint64
	headers map[string]string
	payload []byte
	// rest is all of it but the payload, as it came: an answer has the same.
	rest []byte
}

func parse(raw []byte) (frame, bool) {
	f := frame{headers: map[string]string{}}
	ok := fields(raw, func(num protowire.Number, whole, bytes []byte, n uint64) {
		switch num {
		case payload:
			f.payload = bytes
			return
		case method:
			f.method = n
		case headers:
			var k, v string
			fields(bytes, func(num protowire.Number, _, bytes []byte, _ uint64) {
				switch num {
				case key:
					k = string(bytes)
				case value:
					v = string(bytes)
				}
			})
			f.headers[k] = v
		}
		f.rest = append(f.rest, whole...)
	})
	return f, ok
}

// fields goes through a message: whole is a field as it is written, and its value
// is in bytes or n, as its type is.
func fields(raw []byte, each func(num protowire.Number, whole, bytes []byte, n uint64)) bool {
	for len(raw) > 0 {
		num, kind, tag := protowire.ConsumeTag(raw)
		if tag < 0 {
			return false
		}
		size := protowire.ConsumeFieldValue(num, kind, raw[tag:])
		if size < 0 {
			return false
		}
		var b []byte
		var n uint64
		switch kind {
		case protowire.BytesType:
			b, _ = protowire.ConsumeBytes(raw[tag:])
		case protowire.VarintType:
			n, _ = protowire.ConsumeVarint(raw[tag:])
		}
		each(num, raw[:tag+size], b, n)
		raw = raw[tag+size:]
	}
	return true
}

func header(b []byte, k, v string) []byte {
	var h []byte
	h = protowire.AppendString(protowire.AppendTag(h, key, protowire.BytesType), k)
	h = protowire.AppendString(protowire.AppendTag(h, value, protowire.BytesType), v)
	return protowire.AppendBytes(protowire.AppendTag(b, headers, protowire.BytesType), h)
}

// parts are the events of which not everything has come.
type parts struct {
	of   map[string][][]byte
	size int
}

// add returns an event once it is whole.
func (p *parts) add(f frame) ([]byte, bool) {
	sum, _ := strconv.Atoi(f.headers["sum"])
	if sum <= 1 {
		return f.payload, true
	}
	seq, err := strconv.Atoi(f.headers["seq"])
	if err != nil || seq < 0 || seq >= sum || sum > maxFrame/1024 {
		return nil, false
	}
	// Those that never became whole are sent again if they matter.
	if p.size += len(f.payload); p.size > maxFrame || p.of == nil {
		p.of, p.size = map[string][][]byte{}, len(f.payload)
	}
	id := f.headers["message_id"]
	have := p.of[id]
	if len(have) != sum {
		have = make([][]byte, sum)
		p.of[id] = have
	}
	have[seq] = f.payload
	var all []byte
	for _, part := range have {
		if part == nil {
			return nil, false
		}
		all = append(all, part...)
	}
	delete(p.of, id)
	p.size -= len(all)
	return all, true
}

// tuned is what an answer to a ping may carry.
func tuned(raw []byte) (time.Duration, bool) {
	var t tuning
	if json.Unmarshal(raw, &t) != nil || t.PingInterval <= 0 {
		return 0, false
	}
	return t.every(), true
}
