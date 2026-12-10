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

// Keep the original destination until the producer has sent its advertised
// byte count. A disconnect can look like normal EOF to the remote cat.
const uploadScript = `set -eu
dst=$1
[ ! -d "$dst" ] || { echo "destination is a directory" >&2; exit 1; }
tmp=$(mktemp "${dst%/*}/.octays-upload.XXXXXXXX")
trap 'rm -f "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
cat > "$tmp"
[ "$(wc -c < "$tmp")" -eq "$2" ] || { echo "incomplete upload" >&2; exit 1; }
mv -f "$tmp" "$dst"
printf 'octays-ok %s\n' "$2" >&2`

const downloadScript = `set -eu
[ -f "$1" ] || { echo "expected a regular file" >&2; exit 1; }
size=$(wc -c < "$1")
printf 'octays-size %d\n' "$size" >&2
cat "$1"
printf 'octays-ok %d\n' "$size" >&2`

type boundedDiagnostic struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	onSize func(int64)
}

func (d *boundedDiagnostic) Write(b []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.buf.Write(b[:min(len(b), 4096-d.buf.Len())])
	if d.onSize == nil {
		return len(b), nil
	}
	if end := bytes.IndexByte(d.buf.Bytes(), '\n'); end >= 0 {
		if size, ok := transferSize(string(d.buf.Bytes()[:end]), "octays-size "); ok {
			d.buf.Next(end + 1)
			d.onSize(size)
		}
		d.onSize = nil
	}
	return len(b), nil
}

func transferSize(line, prefix string) (int64, bool) {
	value, ok := strings.CutPrefix(line, prefix)
	size, err := strconv.ParseInt(value, 10, 64)
	return size, ok && err == nil && size >= 0
}

func (c *Client) fileStream(ctx context.Context, t Target, args []string, stdin io.Reader, stdout io.Writer, onSize func(int64)) (int64, error) {
	diagnostic := boundedDiagnostic{onSize: onSize}
	err := c.exec(ctx, t, args, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: &diagnostic})
	diagnostic.mu.Lock()
	defer diagnostic.mu.Unlock()
	msg := strings.TrimSpace(diagnostic.buf.String())
	if err != nil {
		if msg != "" {
			return 0, fmt.Errorf("%w: %s", err, msg)
		}
		return 0, err
	}
	size, ok := transferSize(msg, "octays-ok ")
	if !ok {
		return 0, errors.New("missing transfer completion from container")
	}
	return size, nil
}

func validateFilePath(name string) error {
	if !path.IsAbs(name) || strings.ContainsRune(name, 0) || strings.HasSuffix(name, "/") || path.Base(name) == "." || path.Base(name) == ".." {
		return errors.New("enter an absolute container file path including the filename")
	}
	return nil
}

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
	sent, err := c.fileStream(ctx, t, []string{"/bin/sh", "-c", uploadScript, "sh", remote, strconv.FormatInt(stat.Size(), 10)}, file, nil, nil)
	if err == nil && sent != stat.Size() {
		return errors.New("incomplete upload")
	}
	return err
}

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
	// returning it. Record it before committing the staged file.
	out := &fileSink{file: file, progress: progress}
	size, err := c.fileStream(ctx, t, []string{"/bin/sh", "-c", downloadScript, "sh", remote}, nil, out, progress.setSize)
	out.mu.Lock()
	defer out.mu.Unlock()
	if err := errors.Join(err, out.err, file.Close(), ctx.Err()); err != nil {
		return err
	}
	if size != out.n {
		return errors.New("incomplete download")
	}
	return os.Rename(file.Name(), local)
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
