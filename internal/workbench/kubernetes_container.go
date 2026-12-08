package workbench

import (
	"context"
	"errors"
	"path"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"octays/internal/kube"
	"octays/internal/sshconn"
)

var (
	hitKubeTerminal       = tree.ID(kubeHits, "container-terminal")
	hitKubeUpload         = tree.ID(kubeHits, "upload")
	hitKubeDownload       = tree.ID(kubeHits, "download")
	hitKubeCancelTransfer = tree.ID(kubeHits, "cancel-transfer")
)

func (k *kubeWorkspace) target() (kube.Target, bool) {
	ns, name := k.objectName()
	t := kube.Target{Namespace: ns, Pod: name, Container: k.container.value()}
	return t, k.isPod() && t.Namespace != "" && t.Pod != "" && t.Container != ""
}

func (k *kubeWorkspace) clearTransfer() {
	k.transferJob.stop()
	k.transferred = false
}
func (k *kubeWorkspace) clearContainer() {
	k.clearLog()
	k.clearTransfer()
	k.filePath.SetText("")
}

func (s *State) openKubeTerminal(k *kubeWorkspace) {
	t, ok := k.target()
	if !ok {
		return
	}
	store := s.secrets.vault
	profile := k.profile
	relay := newNotifyRelay(s.options.Invalidate)
	ctx, cancel := context.WithCancel(context.Background())
	conn := &streamConn{method: "pods/exec", notify: relay.call, cancel: cancel, status: sshconn.Status{Version: 1, Phase: sshconn.PhaseConnecting}}
	go conn.run(ctx, func(ctx context.Context, _ streamRequest) (Shell, error) {
		client, err := profile.connect(store)
		if err != nil {
			return nil, err
		}
		shell, err := client.OpenTerminal(ctx, t, relay.call)
		if err != nil {
			return nil, err
		}
		return shell, nil
	}, streamRequest{})
	cluster := profile.title()
	for _, other := range s.kubernetes.clusters {
		if other != k && other.profile.title() == cluster {
			cluster += " (" + profile.sourceLabel() + ")"
			break
		}
	}
	title := cluster + " · " + t.Namespace + "/" + t.Pod + " · " + t.Container
	host := Host{Label: title, Protocol: protocolKubeExec, InteractiveOnly: true}
	session := s.createHostSessionWithConnection(host, title, conn, kube.ShellCommand, relay)
	if session == nil {
		conn.Cancel()
		s.showActionError(s.messages.Kubernetes.Terminal, s.messages.KeyUnavailable)
		return
	}
	s.pendingFocus = s.activeTerminalFocusHit()
}

func (s *State) transferKubeFile(k *kubeWorkspace, upload bool) {
	t, ok := k.target()
	remote := k.filePath.Text()
	if !ok || remote == "" || k.transferJob.done != nil {
		return
	}
	m := s.messages.Kubernetes
	var local string
	var err error
	if upload {
		var paths []string
		paths, err = s.options.OpenFiles(app.OpenFileOptions{Title: m.Upload})
		if len(paths) > 0 {
			local = paths[0]
		}
	} else {
		local, err = s.options.SaveFile(app.SaveFileOptions{Title: m.Download, SuggestedName: path.Base(remote)})
	}
	if errors.Is(err, app.ErrCanceled) {
		return
	}
	if err != nil {
		k.clearTransfer()
		k.transferJob.err = err
		return
	}
	if local == "" {
		return
	}
	k.clearTransfer()
	store := s.secrets.vault
	profile := k.profile
	startKubeJob(&k.transferJob, s.options.Invalidate, func(ctx context.Context) (struct{}, error) {
		client, err := profile.connect(store)
		if err == nil {
			if upload {
				err = client.Upload(ctx, t, local, remote)
			} else {
				err = client.Download(ctx, t, remote, local)
			}
		}
		return struct{}{}, err
	}, func(struct{}) { k.transferred = true })
}

func (s *State) declareKubeFileActions(c ui.C, k *kubeWorkspace) {
	m := s.messages.Kubernetes
	_, ready := k.target()
	field := ui.TextField(c, &k.filePath.Field, m.FilePath, m.FilePath).FillWidth()
	if field.Changed() {
		k.clearTransfer()
	}
	busy := k.transferJob.done != nil
	ui.Row(c).Gap(4).Children(func() {
		disabled := !ready || k.filePath.Text() == "" || busy
		ui.Button(c, m.Upload).Small().Hit(hitKubeUpload, m.Upload).Disabled(disabled)
		ui.Button(c, m.Download).Small().Hit(hitKubeDownload, m.Download).Disabled(disabled)
		if busy {
			ui.Button(c, m.CancelTransfer).Small().Hit(hitKubeCancelTransfer, m.CancelTransfer)
		}
	})
	s.kubeJobStatus(c, &k.transferJob)
	if k.transferred {
		ui.Text(c, m.Transferred).Color(s.pal.muted)
	}
}
