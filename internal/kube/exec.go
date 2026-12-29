// Container operations use the selected context's credentials for a single
// namespaced pods/exec request, including when Pods cannot be listed or read.
package kube

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/streaming/pkg/httpstream"
)

type Target struct{ Namespace, Pod, Container string }

func (t Target) validate() error {
	if len(validation.IsDNS1123Label(t.Namespace)) != 0 || len(validation.IsDNS1123Subdomain(t.Pod)) != 0 || len(validation.IsDNS1123Label(t.Container)) != 0 {
		return errors.New("invalid namespace, Pod or container name")
	}
	return nil
}

const ShellCommand = `TERM=xterm-256color; export TERM; [ -x /bin/bash ] && ([ -x /usr/bin/script ] && /usr/bin/script -q -c "/bin/bash" /dev/null || exec /bin/bash) || exec /bin/sh`

func (c *Client) exec(ctx context.Context, target Target, args []string, streams remotecommand.StreamOptions) error {
	if err := target.validate(); err != nil {
		return err
	}
	// Build the URL from the REST client's API prefix, without its short
	// timeout query parameter used by list and log requests.
	u := c.api.Post().Namespace(target.Namespace).Resource("pods").Name(target.Pod).SubResource("exec").URL()
	q := u.Query()
	q.Del("timeout")
	q.Set("container", target.Container)
	for _, arg := range args {
		q.Add("command", arg)
	}
	q.Set("stdin", strconv.FormatBool(streams.Stdin != nil))
	q.Set("stdout", strconv.FormatBool(streams.Stdout != nil))
	q.Set("stderr", strconv.FormatBool(streams.Stderr != nil))
	q.Set("tty", strconv.FormatBool(streams.Tty))
	u.RawQuery = q.Encode()

	ws, err := remotecommand.NewWebSocketExecutor(c.streamConfig, http.MethodGet, u.String())
	if err != nil {
		return err
	}
	spdy, err := remotecommand.NewSPDYExecutor(c.streamConfig, http.MethodPost, u)
	if err != nil {
		return err
	}
	executor, err := remotecommand.NewFallbackExecutor(ws, spdy, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	})
	if err != nil {
		return err
	}
	return executor.StreamWithContext(ctx, streams)
}

// A transfer runs one script in the container. The script does its work and
// then waits on stdin until the client closes it, so the client learns that
// the transfer finished while the session is still open. Nothing depends on
// what the process writes just before it exits, nor on stderr: exec streams
// pass through proxies, and one that closes both sides of a connection as
// soon as one direction has ended (Rancher's proxy does) drops what was still
// on its way. A lost final line on stderr used to make a finished transfer
// look failed. An upload keeps its staging file until the advertised byte
// count has arrived, because a disconnect can look like a normal end of
// input to the remote reader. stderr carries diagnostics only.
const uploadScript = `set -eu
dst=$1
[ ! -d "$dst" ] || { echo "destination is a directory" >&2; exit 1; }
tmp=$(mktemp "${dst%/*}/.octays-upload.XXXXXXXX")
trap 'rm -f "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
# Exactly the advertised bytes are read: the end of stdin comes later, with
# the acknowledgement. (head rejects a count of 0 on BSD.)
if [ "$2" -eq 0 ]; then : > "$tmp"; else head -c "$2" > "$tmp"; fi
[ "$(wc -c < "$tmp")" -eq "$2" ] || { echo "incomplete upload" >&2; exit 1; }
mv -f "$tmp" "$dst"
printf 'octays-ok %s\n' "$2"
cat > /dev/null`

const downloadScript = `set -eu
[ -f "$1" ] || { echo "expected a regular file" >&2; exit 1; }
printf 'octays-file %d\n' "$(wc -c < "$1")"
cat "$1"
cat > /dev/null`

// lineLimit bounds the stdout line that states a file's size or completes an
// upload; diagnosticLimit is what is kept of stderr for an error message.
const (
	lineLimit       = 128
	diagnosticLimit = 4096
)

// diagnostic keeps the first of what the script wrote to stderr.
type diagnostic struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (d *diagnostic) Write(b []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.buf.Write(b[:min(len(b), diagnosticLimit-d.buf.Len())])
	return len(b), nil
}

func (d *diagnostic) text() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.TrimSpace(d.buf.String())
}

// settleFor is how long a finished transfer waits for its session to end
// before the client hangs up. The acknowledgement normally ends it at once.
// A proxy can lose the acknowledgement: the script is then still waiting on
// stdin, and its work is done.
var settleFor = 5 * time.Second

// holdOpen is the stdin of a transfer: the data of an upload, then nothing
// until the transfer is acknowledged. The script's last command reads stdin,
// so it returns, and the process exits, only when the client ends stdin.
type holdOpen struct {
	data  io.Reader
	acked func()
	done  chan struct{}
	once  sync.Once
}

func newHoldOpen(data io.Reader, acked func()) *holdOpen {
	return &holdOpen{data: data, acked: acked, done: make(chan struct{})}
}

// acknowledge ends the transfer's stdin.
func (h *holdOpen) acknowledge() {
	h.once.Do(func() {
		close(h.done)
		if h.acked != nil {
			h.acked()
		}
	})
}

// Read is called by the one goroutine that copies stdin to the container.
func (h *holdOpen) Read(p []byte) (int, error) {
	if h.data != nil {
		n, err := h.data.Read(p)
		switch {
		case n > 0:
			if err == io.EOF {
				h.data, err = nil, nil // the data ended with these bytes; hold from the next read
			}
			return n, err
		case err == nil:
			return 0, nil // nothing right now; the copy asks again
		case err != io.EOF:
			h.data = nil
			return 0, err
		}
		h.data = nil
	}
	<-h.done
	return 0, io.EOF
}

// runScript runs one transfer script. It returns what the script wrote to
// stderr and the outcome of the exec itself: a nil error means the process
// exited 0. The caller has usually settled the transfer before then, from
// what the script wrote to stdout.
func (c *Client) runScript(ctx context.Context, t Target, args []string, hold *holdOpen, stdout io.Writer) (string, error) {
	var notes diagnostic
	err := c.exec(ctx, t, args, remotecommand.StreamOptions{Stdin: hold, Stdout: stdout, Stderr: &notes})
	hold.acknowledge() // release stdin if the script ended without waiting for that
	text := notes.text()
	if err != nil && text != "" {
		return text, fmt.Errorf("%w: %s", err, text)
	}
	return text, err
}

func transferSize(line, prefix string) (int64, bool) {
	value, ok := strings.CutPrefix(line, prefix)
	size, err := strconv.ParseInt(value, 10, 64)
	return size, ok && err == nil && size >= 0
}

func quoted(b []byte) string {
	return strconv.Quote(string(b[:min(len(b), lineLimit)]))
}

// fileLead reads the size line that opens a download, then passes the file's
// bytes to the file. It acknowledges the transfer once the advertised count
// has arrived, so the script exits then and not before.
type fileLead struct {
	mu     sync.Mutex
	file   *fileSink
	onSize func(int64)
	hold   *holdOpen
	line   []byte // the unfinished size line
	size   int64  // -1 until the size line has been read
	err    error
}

func newFileLead(file *fileSink, onSize func(int64), hold *holdOpen) *fileLead {
	return &fileLead{file: file, onSize: onSize, hold: hold, size: -1}
}

func (l *fileLead) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return 0, l.err
	}
	written := 0
	if l.size < 0 {
		end := bytes.IndexByte(b, '\n')
		if end < 0 {
			if len(l.line)+len(b) > lineLimit {
				return 0, l.fail("unexpected data instead of the file's size from the container: " + quoted(append(l.line, b...)))
			}
			l.line = append(l.line, b...)
			return len(b), nil
		}
		line := append(l.line, b[:end]...)
		l.line = nil
		size, ok := transferSize(string(line), "octays-file ")
		if !ok {
			return 0, l.fail("unexpected data instead of the file's size from the container: " + quoted(line))
		}
		l.size = size
		if l.onSize != nil {
			l.onSize(size)
		}
		b, written = b[end+1:], end+1
	}
	n, err := l.file.Write(b)
	if l.file.written() >= l.size {
		l.hold.acknowledge()
	}
	return written + n, err
}

// fail records why the stream cannot be read and lets the script finish: the
// file is not complete, so nothing is acknowledged.
func (l *fileLead) fail(message string) error {
	l.err = errors.New(message)
	l.hold.acknowledge()
	return l.err
}

// result is the advertised size (-1 if none arrived) and why the stream could
// not be read, if it could not.
func (l *fileLead) result() (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.size, l.err
}

// uploadDone reads the line the script prints once the file is in place, and
// acknowledges the transfer so the script can exit.
type uploadDone struct {
	mu   sync.Mutex
	hold *holdOpen
	line []byte
	done bool
}

func (a *uploadDone) Write(b []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.done {
		return len(b), nil
	}
	a.line = append(a.line, b...)
	for {
		end := bytes.IndexByte(a.line, '\n')
		if end < 0 {
			if len(a.line) > lineLimit {
				a.line = nil // not our line; keep only what a short line could still occupy
			}
			return len(b), nil
		}
		line := a.line[:end]
		a.line = a.line[end+1:]
		if _, ok := transferSize(string(line), "octays-ok "); ok {
			a.done = true
			a.hold.acknowledge()
			return len(b), nil
		}
	}
}

func (a *uploadDone) finished() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.done
}

func validateFilePath(name string) error {
	if !path.IsAbs(name) || strings.ContainsRune(name, 0) || strings.HasSuffix(name, "/") || path.Base(name) == "." || path.Base(name) == ".." {
		return errors.New("enter an absolute container file path including the filename")
	}
	return nil
}

// Upload copies local to the container's remote path. It reports success once
// the container's script says the file is in place; how the session ends
// after that does not matter.
func (c *Client) Upload(ctx context.Context, t Target, local, remote string) error {
	if err := validateFilePath(remote); err != nil {
		return err
	}
	info, err := os.Stat(local)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("select a regular file to upload")
	}
	file, err := os.Open(local)
	if err != nil {
		return err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return err
	}
	if !stat.Mode().IsRegular() {
		return errors.New("select a regular file to upload")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hold := newHoldOpen(file, sync.OnceFunc(func() { time.AfterFunc(settleFor, cancel) }))
	done := &uploadDone{hold: hold}
	notes, err := c.runScript(ctx, t, []string{"/bin/sh", "-c", uploadScript, "sh", remote, strconv.FormatInt(stat.Size(), 10)}, hold, done)
	if done.finished() {
		return nil
	}
	if err == nil {
		err = errors.New("missing transfer completion from container")
		if notes != "" {
			err = fmt.Errorf("%w: %s", err, notes)
		}
	}
	return err
}

// Download copies the container's remote file to local. It reports success once
// the advertised number of bytes has arrived; how the session ends after that
// does not matter.
func (c *Client) Download(ctx context.Context, t Target, remote, local string, progress *DownloadProgress) error {
	if err := validateFilePath(remote); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(local), ".octays-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	// client-go's remotecommand can log an output writer error without
	// returning it, and can return before the copy ends when the context is
	// canceled. Record both under a lock, before committing the staged file.
	out := &fileSink{file: file, progress: progress}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hold := newHoldOpen(nil, sync.OnceFunc(func() { time.AfterFunc(settleFor, cancel) }))
	lead := newFileLead(out, progress.setSize, hold)
	notes, err := c.runScript(ctx, t, []string{"/bin/sh", "-c", downloadScript, "sh", remote}, hold, lead)
	size, leadErr := lead.result()
	if leadErr != nil {
		return leadErr
	}
	if size < 0 {
		// The script states the size before anything else, so it did not get
		// that far, or nothing of the stream arrived.
		if err == nil {
			err = errors.New("missing file size from container")
			if notes != "" {
				err = fmt.Errorf("%w: %s", err, notes)
			}
		}
		return err
	}
	if out.written() < size {
		if err == nil {
			if err = out.failure(); err == nil {
				err = ctx.Err()
			}
		}
		if err == nil {
			err = fmt.Errorf("incomplete download: %d of %d bytes", out.written(), size)
		}
		return err
	}
	return errors.Join(file.Close(), os.Rename(file.Name(), local))
}

type fileSink struct {
	file     *os.File
	progress *DownloadProgress
	mu       sync.Mutex
	n        int64
	err      error
}

func (s *fileSink) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.file.Write(b)
	s.n += int64(n)
	if s.progress != nil && n > 0 {
		s.progress.done.Store(s.n)
		s.progress.notify()
	}
	if err != nil {
		s.err = err
	}
	return n, err
}

func (s *fileSink) written() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

func (s *fileSink) failure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}
