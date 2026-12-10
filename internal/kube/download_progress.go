package kube

import "sync/atomic"

// DownloadProgress tracks one download. The exec stream delivers the size
// on stderr and file data on stdout, which client-go copies concurrently.
type DownloadProgress struct {
	done, size atomic.Int64
	pending    atomic.Bool
	invalidate func()
}

func NewDownloadProgress(invalidate func()) *DownloadProgress {
	p := &DownloadProgress{invalidate: invalidate}
	p.size.Store(-1)
	return p
}

func (p *DownloadProgress) setSize(size int64) {
	if p != nil {
		p.size.Store(size)
		p.notify()
	}
}

func (p *DownloadProgress) notify() {
	if p.invalidate != nil && !p.pending.Swap(true) {
		p.invalidate()
	}
}

// Snapshot returns the bytes written and the advertised size (-1 until known).
// A new change after this read can request another repaint.
func (p *DownloadProgress) Snapshot() (done, size int64) {
	p.pending.Store(false)
	return p.done.Load(), p.size.Load()
}
