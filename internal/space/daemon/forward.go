package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// ForwardHeader is in an HTTP request that is not for the daemon itself: it names a
// Forward, where the daemon takes the request to. In the answer it says what became
// of that (the constants below). What listens at a port never sees it, and cannot
// say it.
const ForwardHeader = "Letterati-Forward"

// What became of a request. Whatever is none of the daemon's own says nothing.
const (
	// ForwardFile is a file as it is, or what HTTP has instead, such as that it has
	// not changed. ForwardListing is a Listing, for a directory.
	ForwardFile    = "file"
	ForwardListing = "listing"
	// ForwardMissing means that there is no such file, ForwardUnreadable that it
	// cannot be read, with the reason, and ForwardMethod that files are only read.
	ForwardMissing    = "missing"
	ForwardUnreadable = "unreadable"
	ForwardMethod     = "method"
	// ForwardSilent means that nothing listens at the port, and ForwardFailed that
	// what does has not answered as HTTP wants it.
	ForwardSilent = "silent"
	ForwardFailed = "failed"
	// ForwardThere answers Check when there is something.
	ForwardThere = "there"
)

// Forward is where a request goes: to a port of this machine, or to a file or
// directory.
type Forward struct {
	Port int
	// Path is absolute.
	Path string
	// Inside serves nothing that is really outside the directory, whatever links
	// lead there. The path itself may be a link.
	Inside bool
	// Check only looks whether there is something.
	Check bool
}

func (f Forward) String() string {
	v := url.Values{}
	if f.Path != "" {
		v.Set("path", f.Path)
	} else {
		v.Set("port", strconv.Itoa(f.Port))
	}
	if f.Inside {
		v.Set("inside", "1")
	}
	if f.Check {
		v.Set("check", "1")
	}
	return v.Encode()
}

func parseForward(s string) (Forward, error) {
	v, err := url.ParseQuery(s)
	if err != nil {
		return Forward{}, err
	}
	f := Forward{Path: v.Get("path"), Inside: v.Get("inside") != "", Check: v.Get("check") != ""}
	if f.Path != "" {
		if !filepath.IsAbs(f.Path) {
			return f, errors.New("the path is not absolute")
		}
		return f, nil
	}
	if f.Port, err = strconv.Atoi(v.Get("port")); err != nil || f.Port < 1 || f.Port > 65535 {
		return f, errors.New("no such port")
	}
	return f, nil
}

// Listing is what is in a directory without an index.html.
type Listing struct {
	Entries []Listed `json:"entries"`
	// More says that some are left out.
	More bool `json:"more"`
}

// Listed is one of them.
type Listed struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
}

// forwarder takes the requests with a ForwardHeader where they go, and leaves the
// rest to next.
func forwarder(next http.Handler) http.Handler {
	ports := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			to, _ := pr.In.Context().Value(forwardTo{}).(Forward)
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", net.JoinHostPort("localhost", strconv.Itoa(to.Port))
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery // also one that Go cannot read
			for _, name := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
				pr.Out.Header[name] = pr.In.Header[name]
			}
		},
		// A connection for each: what listens there may be another program the next time.
		Transport: &http.Transport{DialContext: dialHere, DisableKeepAlives: true, DisableCompression: true},
		ModifyResponse: func(res *http.Response) error {
			res.Header.Del(ForwardHeader)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			what := ForwardFailed
			if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "dial" {
				what = ForwardSilent
			}
			answerForward(w, what, http.StatusBadGateway, "")
		},
		// It would say what goes through.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		named := r.Header.Get(ForwardHeader)
		if named == "" {
			next.ServeHTTP(w, r)
			return
		}
		to, err := parseForward(named)
		r.Header.Del(ForwardHeader)
		switch {
		case err != nil:
			http.Error(w, err.Error(), http.StatusBadRequest)
		case to.Check:
			checkForward(w, r, to)
		case to.Path != "":
			serveForward(w, r, to)
		default:
			ports.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), forwardTo{}, to)))
		}
	})
}

type forwardTo struct{}

// dialHere connects to a port on the loopback, where many a server only listens at
// one of the two addresses.
func dialHere(ctx context.Context, network, address string) (net.Conn, error) {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
	if err == nil || ctx.Err() != nil {
		return conn, err
	}
	if six, other := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("::1", port)); other == nil {
		return six, nil
	}
	return nil, err
}

func answerForward(w http.ResponseWriter, what string, status int, reason string) {
	w.Header().Set(ForwardHeader, what)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, reason)
}

// failForward says why a file is not there or not to be read, and never which.
func failForward(w http.ResponseWriter, err error) {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, errOutside) {
		answerForward(w, ForwardMissing, http.StatusNotFound, "")
		return
	}
	reason := "not a regular file"
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		reason = pe.Err.Error()
	}
	answerForward(w, ForwardUnreadable, http.StatusForbidden, reason)
}

func checkForward(w http.ResponseWriter, r *http.Request, to Forward) {
	if to.Path != "" {
		if _, err := os.Stat(to.Path); err != nil {
			failForward(w, err)
			return
		}
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		conn, err := dialHere(ctx, "tcp", net.JoinHostPort("localhost", strconv.Itoa(to.Port)))
		if err != nil {
			answerForward(w, ForwardSilent, http.StatusBadGateway, "")
			return
		}
		_ = conn.Close()
	}
	answerForward(w, ForwardThere, http.StatusOK, "")
}

// linkPath is the path of a link, cleaned and rooted. Nothing in it may begin with a
// dot, so that nobody opens a .git or an .env.
func linkPath(p string) (string, bool) {
	if !utf8.ValidString(p) {
		return "", false
	}
	p = path.Clean("/" + p)
	return p, !strings.Contains(p, "/.")
}

// serveForward answers with a file or what is in a directory, read anew each time.
func serveForward(w http.ResponseWriter, r *http.Request, to Forward) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		answerForward(w, ForwardMethod, http.StatusMethodNotAllowed, "")
		return
	}
	name, ok := linkPath(r.URL.Path)
	if !ok {
		answerForward(w, ForwardMissing, http.StatusNotFound, "")
		return
	}
	// It may have become a directory, or a file, since the link was made.
	root, err := os.Stat(to.Path)
	if err != nil {
		failForward(w, err)
		return
	}
	dir := to.Path
	if !root.IsDir() {
		// The page's pictures and scripts are beside it.
		dir = filepath.Dir(to.Path)
	}
	inside := ""
	if to.Inside {
		if inside, err = filepath.EvalSymlinks(dir); err != nil {
			failForward(w, err)
			return
		}
	}
	var f *os.File
	var info fs.FileInfo
	at := to.Path
	if name == "/" {
		f, info, err = openWithin(at, "") // wherever that leads
	} else {
		at = filepath.Join(dir, name)
		f, info, err = openWithin(at, inside)
	}
	if err != nil {
		failForward(w, err)
		return
	}
	defer func() { _ = f.Close() }()
	slash := strings.HasSuffix(r.URL.Path, "/")
	switch {
	case info.IsDir() && !slash:
		// What the page there links to is relative to the directory.
		moveForward(w, r, name+"/")
		return
	case !info.IsDir() && slash && name != "/":
		moveForward(w, r, name)
		return
	case !info.IsDir():
		sendForward(w, r, f, info)
		return
	}
	index, info, err := openWithin(filepath.Join(at, "index.html"), inside)
	switch {
	case err == nil:
		defer func() { _ = index.Close() }()
		if !info.IsDir() {
			sendForward(w, r, index, info)
			return
		}
	case !errors.Is(err, fs.ErrNotExist):
		failForward(w, err)
		return
	}
	list, err := listForward(f)
	if err != nil {
		failForward(w, err)
		return
	}
	w.Header().Set(ForwardHeader, ForwardListing)
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodHead {
		_ = json.NewEncoder(w).Encode(list) // whoever asked has left
	}
}

var errOutside = errors.New("outside the directory")

// openWithin opens a file or directory that is really in dir, unless that is empty.
// The kernel says where the one is that is open.
func openWithin(path, dir string) (*os.File, fs.FileInfo, error) {
	f, info, err := openIf(path, func(m fs.FileMode) bool { return m.IsRegular() || m.IsDir() })
	if err != nil || dir == "" {
		return f, info, err
	}
	if real, err := realPath(f); err != nil || !within(real, dir) {
		_ = f.Close()
		return nil, nil, errOutside
	}
	return f, info, nil
}

// sendForward sends a file. The next time it is asked for again, since it may have
// changed, but not sent again when it has not.
func sendForward(w http.ResponseWriter, r *http.Request, f *os.File, info fs.FileInfo) {
	h := w.Header()
	h.Set(ForwardHeader, ForwardFile)
	h.Set("Cache-Control", "no-cache")
	h.Set("Etag", fmt.Sprintf(`"%x-%x"`, info.Size(), info.ModTime().UnixNano()))
	http.ServeContent(w, r, f.Name(), info.ModTime(), f)
}

func moveForward(w http.ResponseWriter, r *http.Request, to string) {
	w.Header().Set(ForwardHeader, ForwardFile)
	w.Header().Set("Location", (&url.URL{Path: to, RawQuery: r.URL.RawQuery}).String())
	w.WriteHeader(http.StatusFound)
}

// listForward is what is in a directory, but for what begins with a dot.
func listForward(dir *os.File) (Listing, error) {
	list := Listing{Entries: []Listed{}}
	for {
		some, err := dir.ReadDir(256)
		for _, e := range some {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if len(list.Entries) == maxFiles {
				list.More = true
				break
			}
			list.Entries = append(list.Entries, Listed{Name: e.Name(), Dir: e.IsDir()})
		}
		if errors.Is(err, io.EOF) || list.More {
			break
		}
		if err != nil {
			return list, err
		}
	}
	slices.SortFunc(list.Entries, func(a, b Listed) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}
