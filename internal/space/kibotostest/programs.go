package kibotostest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"

	connect "connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	ctrlv1 "github.com/felinics/kibotos-sdk/sdks/go/rpc/kibotos/ctrl/v1"
	"github.com/felinics/kibotos-sdk/sdks/go/rpc/kibotos/ctrl/v1/ctrlv1connect"
	"github.com/google/uuid"

	kibotos "github.com/felinics/kibotos-sdk/sdks/go"
)

const (
	out = ctrlv1.OutputStream_OUTPUT_STREAM_STDOUT
	bad = ctrlv1.OutputStream_OUTPUT_STREAM_STDERR
	// maxInput is the most that is taken at once, and piece the most that is sent.
	maxInput = 64 << 10
	piece    = 32 << 10
)

var channels = []ctrlv1.OutputStream{out, bad}

// program is one that runs in a machine, whoever listens to it.
type program struct {
	id   string
	in   session
	stop context.CancelFunc
	kept int

	mu      sync.Mutex
	changed chan struct{} // closed and replaced at every change
	printed map[ctrlv1.OutputStream]*printed
	input   io.WriteCloser
	writers map[string]uint64
	exited  *ctrlv1.ProcessExitedEvent
	reader  int // the last one to come is the only one
	reads   bool
}

// printed is the end of an output, from an offset on.
type printed struct {
	from uint64
	data []byte
	// sent is how far the reader is.
	sent uint64
}

func (p *printed) end() uint64 { return p.from + uint64(len(p.data)) }

func (p *program) change(do func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	do()
	close(p.changed)
	p.changed = make(chan struct{})
}

func refused(code connect.Code, reason ctrlv1.FailureReason) error {
	detail, err := connectproto.NewErrorDetail(&ctrlv1.ErrorDetail{Reason: reason, Message: "it was refused"})
	if err != nil {
		panic(err)
	}
	return connect.NewError(code, "it was refused").WithDetail(detail)
}

// who says which run of which machine a request is for.
func (s *Service) who(ctx context.Context) (session, *Machine, error) {
	credential := ""
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		credential = strings.TrimPrefix(info.RequestHeader().Get("Authorization"), "Bearer ")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		panic(http.ErrAbortHandler)
	}
	in, ok := s.sessions[credential]
	m := s.machines[in.workspace]
	if !ok || m == nil || m.Runs != in.run || m.Status != kibotos.WorkspaceStatusAvailable {
		return in, nil, refused(connect.CodeUnauthenticated, ctrlv1.FailureReason_FAILURE_REASON_UNSPECIFIED)
	}
	return in, m, nil
}

// Start runs a command. It goes on when the stream breaks.
func (s *Service) Start(ctx context.Context, req *ctrlv1.StartRequest, stream ctrlv1connect.ProcessServiceStartServerStream) error {
	in, m, err := s.who(ctx)
	if err != nil {
		return err
	}
	life, stop := context.WithCancel(context.Background())
	s.mu.Lock()
	command := exec.CommandContext(life, "docker", append([]string{"exec", "-i", "-u", "agent", m.Container}, req.GetArgv()...)...) //nolint:gosec // only tests run it
	p := &program{id: uuid.NewString(), in: in, stop: stop, kept: s.kept, changed: make(chan struct{}), printed: map[ctrlv1.OutputStream]*printed{out: {}, bad: {}}, writers: map[string]uint64{}}
	s.programs[p.id] = p
	s.mu.Unlock()
	if req.GetPipe().GetStdin() {
		if p.input, err = command.StdinPipe(); err != nil {
			return err
		}
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := command.StderrPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		stop()
		return err
	}
	var copied sync.WaitGroup
	copied.Go(func() { p.take(out, stdout) })
	copied.Go(func() { p.take(bad, stderr) })
	go func() {
		copied.Wait()
		_ = command.Wait()
		end := &ctrlv1.ProcessExitedEvent{ExitCode: int32(command.ProcessState.ExitCode()), TerminationReason: ctrlv1.ProcessTerminationReason_PROCESS_TERMINATION_REASON_EXITED} //nolint:gosec // an exit code
		if life.Err() != nil {
			end = &ctrlv1.ProcessExitedEvent{Signal: 9, TerminationReason: ctrlv1.ProcessTerminationReason_PROCESS_TERMINATION_REASON_SIGNALED}
		}
		stop()
		p.change(func() {
			for _, c := range channels {
				end.Channels = append(end.Channels, &ctrlv1.ProcessChannelResult{Channel: c, FinalOffset: p.printed[c].end()})
			}
			p.exited = end
		})
	}()
	return s.follow(ctx, p, nil, func(e event) error {
		switch {
		case e.attached != nil:
			return stream.Send(&ctrlv1.StartResponse{Event: &ctrlv1.StartResponse_Attached{Attached: e.attached}})
		case e.output != nil:
			return stream.Send(&ctrlv1.StartResponse{Event: &ctrlv1.StartResponse_Output{Output: e.output}})
		}
		return stream.Send(&ctrlv1.StartResponse{Event: &ctrlv1.StartResponse_Exited{Exited: e.exited}})
	})
}

// take reads what a program prints. While somebody listens it goes no faster than
// they do, and otherwise what is older than what is kept is lost.
func (p *program) take(c ctrlv1.OutputStream, r io.Reader) {
	b := make([]byte, piece)
	for {
		n, err := r.Read(b)
		for {
			p.mu.Lock()
			to, changed := p.printed[c], p.changed
			full := p.reads && to.end()-to.sent > uint64(p.kept) //nolint:gosec // not negative
			p.mu.Unlock()
			if !full {
				break
			}
			<-changed
		}
		p.change(func() {
			to := p.printed[c]
			to.data = append(to.data, b[:n]...)
			if more := len(to.data) - p.kept; more > 0 && !p.reads {
				to.data, to.from = to.data[more:], to.from+uint64(more)
			}
		})
		if err != nil {
			return
		}
	}
}

type event struct {
	attached *ctrlv1.ProcessAttachedEvent
	output   *ctrlv1.ProcessOutputEvent
	exited   *ctrlv1.ProcessExitedEvent
}

// Attach goes on with a program from where somebody was.
func (s *Service) Attach(ctx context.Context, req *ctrlv1.AttachRequest, stream ctrlv1connect.ProcessServiceAttachServerStream) error {
	p, err := s.program(ctx, req.GetExecId())
	if err != nil {
		return err
	}
	from := map[ctrlv1.OutputStream]uint64{}
	for _, c := range req.GetResumeFrom() {
		from[c.GetChannel()] = c.GetOffset()
	}
	return s.follow(ctx, p, from, func(e event) error {
		switch {
		case e.attached != nil:
			return stream.Send(&ctrlv1.AttachResponse{Event: &ctrlv1.AttachResponse_Attached{Attached: e.attached}})
		case e.output != nil:
			return stream.Send(&ctrlv1.AttachResponse{Event: &ctrlv1.AttachResponse_Output{Output: e.output}})
		}
		return stream.Send(&ctrlv1.AttachResponse{Event: &ctrlv1.AttachResponse_Exited{Exited: e.exited}})
	})
}

// follow sends all that a program prints from offsets on, which are all of it when
// there are none, until it ends or the line is cut.
func (s *Service) follow(ctx context.Context, p *program, from map[ctrlv1.OutputStream]uint64, send func(event) error) error {
	cut, breaks := context.WithCancel(ctx)
	defer breaks()
	s.mu.Lock()
	s.line++
	line := s.line
	s.lines[line] = breaks
	drop := from != nil && s.drops > 0
	if drop {
		s.drops--
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.lines, line)
	}()
	var me int
	attached := &ctrlv1.ProcessAttachedEvent{Pid: 42, ExecId: p.id, InputWriters: true}
	p.change(func() {
		p.reader++
		me, p.reads = p.reader, true
		for _, c := range channels {
			at := p.printed[c]
			at.sent = at.end()
			if wanted, ok := from[c]; ok {
				at.sent = max(wanted, at.from)
			} else if from == nil {
				at.sent = at.from
			}
			start := at.sent
			attached.Channels = append(attached.Channels, &ctrlv1.ProcessChannelOffset{Channel: c, Offset: at.end(), Start: &start})
		}
	})
	defer p.change(func() { p.reads = p.reads && p.reader != me })
	if err := send(event{attached: attached}); err != nil {
		return err
	}
	for {
		var next event
		p.mu.Lock()
		if p.reader != me {
			p.mu.Unlock()
			return refused(connect.CodeAborted, ctrlv1.FailureReason_FAILURE_REASON_CONFLICT)
		}
		for _, c := range channels {
			at := p.printed[c]
			if at.sent == at.end() {
				continue
			}
			data := at.data[at.sent-at.from:]
			data = data[:min(len(data), piece)]
			if drop && len(data) > 1 && c == out {
				at.sent, data, drop = at.sent+1, data[1:], false
			}
			next.output = &ctrlv1.ProcessOutputEvent{Channel: c, Offset: at.sent, Data: append([]byte(nil), data...)}
			break
		}
		changed := p.changed
		if next.output == nil {
			next.exited = p.exited
		}
		p.mu.Unlock()
		if cut.Err() != nil {
			panic(http.ErrAbortHandler)
		}
		if next == (event{}) {
			select {
			case <-changed:
			case <-cut.Done():
			}
			continue
		}
		if err := send(next); err != nil {
			return err
		}
		if next.exited != nil {
			return nil
		}
		p.change(func() {
			at := p.printed[next.output.GetChannel()]
			at.sent = next.output.GetOffset() + uint64(len(next.output.GetData()))
			// What was sent is kept for whoever comes back.
			if more := int(at.sent-at.from) - p.kept; more > 0 { //nolint:gosec // what is in memory
				at.data, at.from = append([]byte(nil), at.data[more:]...), at.from+uint64(more)
			}
		})
	}
}

func (s *Service) program(ctx context.Context, id string) (*program, error) {
	in, _, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.programs[id]; p != nil && p.in == in {
		return p, nil
	}
	return nil, refused(connect.CodeNotFound, ctrlv1.FailureReason_FAILURE_REASON_NOT_FOUND)
}

// end ends all that runs in one run of a machine.
func (s *Service) end(id string, run int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, p := range s.programs {
		if p.in == (session{id, run}) {
			p.stop()
			delete(s.programs, key)
		}
	}
}

// SendInput writes to a program. What a writer sends twice is written once.
func (s *Service) SendInput(ctx context.Context, req *ctrlv1.SendInputRequest) (*ctrlv1.SendInputResponse, error) {
	p, err := s.program(ctx, req.GetExecId())
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.asked[Input]++
	wrong := s.fault(Input)
	s.mu.Unlock()
	if wrong != nil {
		if !wrong.Done {
			panic(http.ErrAbortHandler)
		}
		defer panic(http.ErrAbortHandler)
	}
	conflict := refused(connect.CodeFailedPrecondition, ctrlv1.FailureReason_FAILURE_REASON_CONFLICT)
	data := req.GetData()
	if len(data) > maxInput {
		return nil, refused(connect.CodeInvalidArgument, ctrlv1.FailureReason_FAILURE_REASON_UNSPECIFIED)
	}
	res := &ctrlv1.SendInputResponse{}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.input == nil || p.exited != nil {
		return nil, conflict
	}
	if w := req.GetWriter(); w != nil {
		seen := p.writers[w.GetId()]
		if w.GetOffset() > seen {
			return nil, conflict
		}
		data = data[min(seen-w.GetOffset(), uint64(len(data))):]
		seen += uint64(len(data))
		p.writers[w.GetId()], res.WriterOffset = seen, &seen
	}
	input := p.input
	// The one that reads it may wait for what it prints to be read, which needs the
	// lock.
	p.mu.Unlock()
	_, err = input.Write(data)
	p.mu.Lock()
	if err != nil {
		return nil, conflict
	}
	return res, nil
}

// CloseStdin ends what a program reads.
func (s *Service) CloseStdin(ctx context.Context, req *ctrlv1.CloseStdinRequest) (*ctrlv1.CloseStdinResponse, error) {
	p, err := s.program(ctx, req.GetExecId())
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.input != nil {
		if err := p.input.Close(); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			return &ctrlv1.CloseStdinResponse{}, nil //nolint:nilerr // it has ended
		}
	}
	return &ctrlv1.CloseStdinResponse{}, nil
}

// SendSignal ends a program: what it runs in the container sees that nobody is there
// any more.
func (s *Service) SendSignal(ctx context.Context, req *ctrlv1.SendSignalRequest) (*ctrlv1.SendSignalResponse, error) {
	p, err := s.program(ctx, req.GetExecId())
	if err != nil {
		return nil, err
	}
	p.stop()
	return &ctrlv1.SendSignalResponse{}, nil
}
