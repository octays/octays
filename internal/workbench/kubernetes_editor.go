package workbench

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"octays/internal/kube"
)

var (
	hitKubeCreate     = tree.ID(kubeHits, "create-resource")
	hitKubeEdit       = tree.ID(kubeHits, "edit-resource")
	hitManifestCancel = tree.ID(kubeHits, "manifest-cancel")
	hitManifestCommit = tree.ID(kubeHits, "manifest-commit")
	hitManifestBack   = tree.ID(kubeHits, "manifest-back")
	hitManifestImport = tree.ID(kubeHits, "manifest-import")
)

type kubeEditor struct {
	preview        kubeInput
	cluster        *kubeWorkspace
	profile        savedKubeProfile
	kind           kube.Resource
	original       *kube.Manifest
	client         *kube.Client
	edit, writing  bool
	created        int
	yaml           kubeInput
	defaultNS, err string
	ready          []kube.Manifest
	job            kubeJob
}

func (s *State) openKubeEditor(k *kubeWorkspace, edit bool) {
	row := k.selected
	kind := kube.Builtin(k.resource)
	ns := k.listNamespace()
	if k.groupScope.KindGroup != "" {
		kind = kube.Builtin(k.groupScope.KindGroup)
		ns = k.groupScope.Namespace
	}
	if row.Resource != "" {
		kind = kube.Builtin(row.Resource)
		if row.Custom != nil {
			kind = *row.Custom
		}
		if row.Namespace != "" {
			ns = row.Namespace
		}
	}
	if !edit && row.Instances != nil {
		kind = *row.Instances
	}
	if kind.Name == "" {
		kind = kube.Builtin("deployments")
	}
	if edit && row.Name == "" {
		return
	}
	e := &kubeEditor{cluster: k, kind: kind, profile: k.profile, edit: edit, defaultNS: ns}
	s.kubernetes.editor = e
	s.modal = modalKubeManifest
	if !edit {
		e.loadYAML(kind.NewManifest(ns))
		return
	}
	store := s.secrets.vault
	type loaded struct {
		client *kube.Client
		doc    kube.Manifest
	}
	startKubeJob(&e.job, s.options.Invalidate, func(ctx context.Context) (loaded, error) {
		client, err := e.profile.connect(store)
		if err != nil {
			return loaded{}, err
		}
		doc, err := client.FetchManifest(ctx, kind, row.Namespace, row.Name, row.UID)
		return loaded{client, doc}, err
	}, func(v loaded) {
		e.client = v.client
		if e.loadYAML(v.doc) {
			e.original = &v.doc
		}
	})
}

func (e *kubeEditor) loadYAML(doc kube.Manifest) bool {
	text, err := doc.YAML()
	if err != nil {
		e.err = err.Error()
		return false
	}
	e.yaml.SetText(text)
	e.yaml.Select(0, 0)
	return true
}

func manifestsText(docs []kube.Manifest) (string, error) {
	texts := make([]string, 0, len(docs))
	for _, doc := range docs {
		text, err := doc.YAML()
		if err != nil {
			return "", err
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, "---\n"), nil
}

func (s *State) clickManifest(id gfx.ID) {
	e := s.kubernetes.editor
	if e == nil {
		return
	}
	if id == hitManifestCancel {
		if !e.writing {
			s.closeModal()
		}
		return
	}
	if e.job.done != nil {
		return
	}
	switch id {
	case hitManifestBack:
		e.ready = nil
	case hitManifestImport:
		paths, err := s.options.OpenFiles(app.OpenFileOptions{Title: s.messages.Kubernetes.ImportYAML})
		if errors.Is(err, app.ErrCanceled) || (err == nil && len(paths) == 0) {
			return
		}
		if err == nil {
			var f *os.File
			f, err = os.Open(paths[0])
			if err == nil {
				defer f.Close()
				const limit = 4 << 20
				var data []byte
				data, err = io.ReadAll(io.LimitReader(f, limit+1))
				if err == nil && len(data) > limit {
					err = errors.New(s.messages.Kubernetes.ManifestTooLarge)
				}
				if err == nil {
					e.yaml.SetText(string(data))
					e.yaml.Select(0, 0)
					e.err = ""
					e.ready = nil
				}
			}
		}
		if err != nil {
			e.err = err.Error()
		}
	case hitManifestCommit:
		if e.edit && e.original == nil {
			return
		}
		if len(e.ready) > 0 {
			s.commitManifests(e)
			return
		}
		text := e.yaml.Text()
		e.err = ""
		store, client, kind, original := s.secrets.vault, e.client, e.kind, e.original
		type plan struct {
			docs   []kube.Manifest
			client *kube.Client
		}
		startKubeJob(&e.job, s.options.Invalidate, func(ctx context.Context) (plan, error) {
			if client == nil {
				var err error
				client, err = e.profile.connect(store)
				if err != nil {
					return plan{}, err
				}
			}
			docs, err := client.PrepareManifests(ctx, text, e.defaultNS, kind, original)
			return plan{docs, client}, err
		}, func(v plan) {
			e.client = v.client
			text, err := manifestsText(v.docs)
			if err != nil {
				e.err = err.Error()
				return
			}
			e.ready = v.docs
			e.preview.SetText(text)
			e.preview.Select(0, 0)
		})
	}
}

func (s *State) commitManifests(e *kubeEditor) {
	e.writing = true
	e.created = 0
	e.err = ""
	docs, client, original := e.ready, e.client, e.original
	type outcome struct {
		count int
		err   error
	}
	startKubeJob(&e.job, s.options.Invalidate, func(ctx context.Context) (outcome, error) {
		for i, doc := range docs {
			if err := client.WriteManifest(ctx, doc, original); err != nil {
				return outcome{i, fmt.Errorf("%s/%s: %w", doc.Resource.Kind, doc.Object.GetName(), err)}, nil
			}
		}
		return outcome{count: len(docs)}, nil
	}, func(v outcome) {
		e.writing = false
		if v.count > 0 && s.kubernetes.active == e.cluster {
			e.cluster.clearList()
			s.readKubeResource(false, false)
		}
		if v.err == nil {
			e.cluster.writeNotice = fmt.Sprintf(s.messages.Kubernetes.WriteSuccess, v.count)
			s.closeModal()
			return
		}
		e.ready = nil
		e.err = v.err.Error()
		if apierrors.IsConflict(v.err) && original != nil {
			e.err = s.messages.Kubernetes.ConflictHint + " " + e.err
		}
		if v.count > 0 {
			text, _ := manifestsText(docs[v.count:])
			e.yaml.SetText(text)
			e.yaml.Select(0, 0)
			e.created = v.count
		}
	})
}

func (s *State) declareManifest(c ui.C) {
	e, m := s.kubernetes.editor, s.messages.Kubernetes
	if e == nil {
		return
	}
	title := m.NewObject
	if e.edit {
		title = m.EditObject
	}
	busy := e.job.done != nil
	viewport := dialogViewport(c)
	dialog := ui.Dialog(c, ui.DialogSpec{Title: title, Width: min(float32(900), viewport.Width-12), Height: min(float32(720), viewport.Height-12), Layer: dialogLayer, Scope: dialogScope, CloseID: hitManifestCancel})
	dialog.Body(func() {
		ui.Text(c, e.profile.title()+"   ·   "+e.profile.sourceLabel()).Color(s.pal.muted).FontSize(12).Ellipsis()
		if e.ready != nil {
			ui.Scroll(c).FillWidth().Height(min(float32(66), float32(24*len(e.ready)))).Scrollbars().Children(func() {
				for _, doc := range e.ready {
					obj := doc.Object
					name := obj.GetName()
					if obj.GetNamespace() != "" {
						name = obj.GetNamespace() + "/" + name
					}
					ui.Text(c, doc.Resource.Kind+"   "+name).Pad(5)
				}
			})
			ui.TextArea(c, &e.preview.Field, "YAML", "").Grow(1).FillWidth().ReadOnly(true)
		} else if !e.edit || e.original != nil {
			ui.Row(c).FillWidth().Items(ui.Center).Children(func() {
				ui.Text(c, "YAML").Grow(1)
				ui.Button(c, m.ImportYAML).Small().Ghost().Disabled(busy).Hit(hitManifestImport, m.ImportYAML)
			})
			ui.TextArea(c, &e.yaml.Field, "YAML", "apiVersion: v1").FillWidth().Grow(1).Disabled(busy)
		}
		s.kubeJobStatus(c, &e.job)
		if e.created > 0 {
			ui.Wrap(c, fmt.Sprintf(m.PartialCreate, e.created)).FontSize(12)
		}
		if e.err != "" {
			ui.Wrap(c, strings.TrimSpace(e.err)).Color(s.pal.danger).FontSize(12)
		}
	})
	dialog.Footer(func() {
		label := m.Review
		if e.ready != nil {
			label = m.CommitCreate
			if e.edit {
				label = m.CommitEdit
			}
		}
		actions := []components.ButtonAction{{ID: hitManifestCancel, Label: s.messages.Cancel, Variant: components.ButtonOutline, Disabled: e.writing}}
		if e.ready != nil {
			actions = append(actions, components.ButtonAction{ID: hitManifestBack, Label: m.BackEdit, Variant: components.ButtonOutline, Disabled: busy})
		}
		actions = append(actions, components.ButtonAction{ID: hitManifestCommit, Label: label, Variant: components.ButtonDefault, Disabled: busy || (e.edit && e.original == nil)})
		s.dialogActionFooter(c, actions...)
	})
}
