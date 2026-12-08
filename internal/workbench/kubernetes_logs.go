package workbench

import (
	"context"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/vivaui/viva/ui"
)

type kubeLogMode uint8

const (
	kubeLogPrevious kubeLogMode = iota
	kubeLogFollowing
)

const kubeLogTailBytes = 64 << 10

// The reader writes chunks as they arrive. A busy stream requests at most one
// pending repaint, and the window takes a snapshot only when the tail changes.
type kubeLogTail struct {
	mu         sync.Mutex
	buf        []byte
	dirty      bool
	rotated    bool
	invalidate func()
}

func (t *kubeLogTail) Write(p []byte) (int, error) {
	n := len(p)
	t.mu.Lock()
	if n >= kubeLogTailBytes {
		t.rotated = true
		t.buf = t.buf[:0]
		p = p[n-kubeLogTailBytes:]
	}
	t.buf = append(t.buf, p...)
	if drop := len(t.buf) - kubeLogTailBytes; drop > 0 {
		t.rotated = true
		t.buf = t.buf[drop:]
	}
	if t.rotated {
		for len(t.buf) > 0 && !utf8.RuneStart(t.buf[0]) {
			t.buf = t.buf[1:]
		}
	}
	wake := !t.dirty
	t.dirty = true
	t.mu.Unlock()
	if wake && t.invalidate != nil {
		t.invalidate()
	}
	return n, nil
}

// A network read can end halfway through a multibyte character. Keep its bytes
// in the buffer until the next read completes it.
func completeLogBytes(p []byte) []byte {
	for i := len(p) - 1; i >= 0 && len(p)-i < utf8.UTFMax; i-- {
		if utf8.RuneStart(p[i]) {
			if !utf8.FullRune(p[i:]) {
				return p[:i]
			}
			break
		}
	}
	return p
}

func (k *kubeWorkspace) pumpLogTail() {
	t := k.logTail
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.dirty {
		k.log = strings.ToValidUTF8(string(completeLogBytes(t.buf)), "�")
		if t.rotated {
			k.selection = ui.TextSelectionState{}
		}
		t.dirty, t.rotated = false, false
	}
	t.mu.Unlock()
	if k.logJob.done == nil {
		k.logTail = nil
	}
}

func (k *kubeWorkspace) stopLogFollow() {
	if k.logTail != nil {
		k.logJob.stop()
		k.pumpLogTail()
	}
}

func (s *State) readKubeLog(mode kubeLogMode) {
	k := s.kubernetes.active
	if k == nil {
		return
	}
	ns, name := k.objectName()
	if !k.isPod() || name == "" || ns == "" {
		return
	}
	profile, store, container := k.profile, s.secrets.vault, k.container.value()
	k.clearLog()
	k.logMode = mode
	if mode == kubeLogFollowing {
		k.logLoaded = true
		k.logTail = &kubeLogTail{invalidate: s.options.Invalidate}
	}
	tail := k.logTail
	startKubeJob(&k.logJob, s.options.Invalidate, func(ctx context.Context) (string, error) {
		client, err := profile.connect(store)
		if err != nil {
			return "", err
		}
		if tail != nil {
			return "", client.FollowLogs(ctx, ns, name, container, tail)
		}
		return client.PreviousLogs(ctx, ns, name, container)
	}, func(snapshot string) {
		if tail == nil {
			k.log, k.logLoaded = snapshot, true
		}
	})
}
