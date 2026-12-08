package kube

import (
	"bytes"
	"context"
	"io"
	"sync"

	"k8s.io/client-go/tools/remotecommand"
	"octays/internal/termsize"
)

// Terminal bridges client-go's blocking streams to the workbench's nonblocking
// keyboard and output-drain interface. A slow window backpressures the Pod.
type Terminal struct {
	mu            sync.Mutex
	changed       *sync.Cond
	input, output bytes.Buffer
	size          *remotecommand.TerminalSize
	closed        bool
	err           error
	notify, watch func()
	cancel        context.CancelFunc
	done          chan struct{}
}

func (c *Client) OpenTerminal(parent context.Context, t Target, notify func()) (*Terminal, error) {
	if err := t.validate(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	s := &Terminal{notify: notify, cancel: cancel, done: make(chan struct{})}
	s.changed = sync.NewCond(&s.mu)
	go func() {
		err := c.exec(ctx, t, []string{"/bin/sh", "-c", ShellCommand}, remotecommand.StreamOptions{
			Stdin: s, Stdout: terminalOutput{s}, Tty: true, TerminalSizeQueue: s,
		})
		s.mu.Lock()
		s.closed = true
		s.err = err
		close(s.done)
		s.changed.Broadcast()
		s.mu.Unlock()
		cancel()
		s.wake()
	}()
	return s, nil
}

func (s *Terminal) Done() <-chan struct{} { return s.done }
func (s *Terminal) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}
func (s *Terminal) Close() {
	s.mu.Lock()
	s.closed = true
	s.changed.Broadcast()
	s.mu.Unlock()
	s.cancel()
}
func (s *Terminal) wake() {
	s.mu.Lock()
	fn := s.watch
	if fn == nil {
		fn = s.notify
	}
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}
func (s *Terminal) WatchOutput(fn func()) {
	s.mu.Lock()
	s.watch = fn
	pending := s.output.Len() > 0 || s.closed
	s.mu.Unlock()
	if pending {
		s.wake()
	}
}

func (s *Terminal) Write(b []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || len(b) > (4<<20)-s.input.Len() {
		return false
	}
	s.input.Write(b)
	s.changed.Broadcast()
	return true
}
func (s *Terminal) Read(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for !s.closed && s.input.Len() == 0 {
		s.changed.Wait()
	}
	if s.closed {
		return 0, io.EOF
	}
	return s.input.Read(b)
}

type terminalOutput struct{ s *Terminal }

func (w terminalOutput) Write(b []byte) (int, error) {
	s := w.s
	n := 0
	for n < len(b) {
		s.mu.Lock()
		for !s.closed && s.output.Len() >= 1<<20 {
			s.changed.Wait()
		}
		if s.closed {
			s.mu.Unlock()
			return n, io.ErrClosedPipe
		}
		end := n + min(len(b)-n, 1<<20-s.output.Len())
		s.output.Write(b[n:end])
		s.mu.Unlock()
		n = end
		s.wake()
	}
	return n, nil
}
func (s *Terminal) Drain(dst []byte) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	dst = append(dst, s.output.Bytes()...)
	s.output.Reset()
	s.changed.Broadcast()
	return dst
}
func (s *Terminal) Resize(size termsize.Size) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.size = &remotecommand.TerminalSize{Width: uint16(min(max(size.Cols, 1), 65535)), Height: uint16(min(max(size.Rows, 1), 65535))}
	s.changed.Broadcast()
}
func (s *Terminal) Next() *remotecommand.TerminalSize {
	s.mu.Lock()
	defer s.mu.Unlock()
	for !s.closed && s.size == nil {
		s.changed.Wait()
	}
	if s.closed {
		return nil
	}
	size := s.size
	s.size = nil
	return size
}
