package workbench

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"k8s.io/apimachinery/pkg/util/validation"
	"octays/internal/kube"
)

var (
	hitKubeEditConnection = tree.ID(kubeHits, "edit-connection")
	hitKubeAdd            = tree.ID(kubeHits, "add")
	hitKubeImport         = tree.ID(kubeHits, "import")
	hitKubeNameContexts   = tree.ID(kubeHits, "name-contexts")
	hitKubeContextAlias   = tree.Sub(kubeHits, tree.Name("context-alias"))
	hitKubeAdvanced       = tree.ID(kubeHits, "advanced")
	hitKubeField          = tree.Sub(kubeHits, tree.Name("connection-field"))
	hitKubeCATrust        = tree.ID(kubeHits, "ca-file")
	hitKubeTokenFile      = tree.ID(kubeHits, "token-file")
	hitKubeTokenPaste     = tree.ID(kubeHits, "paste-token")
	hitKubeTokenSave      = tree.ID(kubeHits, "save-token")
	hitKubeTokenCancel    = tree.ID(kubeHits, "cancel-token")
)

type kubeContextName struct {
	id, original string
	profile      savedKubeProfile
	alias        kubeInput
}

type kubeAddForm struct {
	edit                               *kubeWorkspace
	original                           savedKubeProfile
	contextID                          string
	loadedConfig                       string
	alias                              kubeInput
	review                             *kubeImport
	names                              []*kubeContextName
	config                             kubeInput
	source                             int
	name, server, namespace, ca, token kubeInput
	method                             int
	paths                              []string
	defaultSource                      string
	advanced                           bool
	invalid                            *kubeInput
	tokenFile                          string
	err                                string
}

func (s *State) openKubeAdd() {
	c := &s.kubernetes
	if c.importJob.done != nil {
		return
	}
	files, _ := kube.SourceFiles("")
	f := &kubeAddForm{defaultSource: strings.Join(files, " · ")}
	f.token.Secure = true
	f.namespace.SetText("default")
	c.importJob.stop()
	c.addForm = f
	s.modal = modalKubeAdd
}

func (s *State) clickKubeAddDialog(id gfx.ID) {
	c := &s.kubernetes
	m := s.messages.Kubernetes
	f := c.addForm
	if f == nil {
		return
	}
	if id == hitKubeTokenCancel {
		s.closeModal()
		return
	}
	if c.importJob.done != nil {
		return
	}
	if f.review != nil {
		if id == hitKubeImport {
			if f.edit != nil {
				s.saveEditedKubeConfig(f, f.review.profiles[f.contextID])
				return
			}
			aliases := map[string]string{}
			for _, row := range f.names {
				if value := row.alias.value(); value != row.original {
					aliases[row.id] = value
				}
			}
			s.saveKubeImport(*f.review, aliases)
		}
		return
	}
	switch id {
	case hitKubeDefault:
		f.paths = nil
		f.err = ""
	case hitKubeOpen:
		paths, err := s.options.OpenFiles(app.OpenFileOptions{Title: m.Open, ShowHiddenFiles: true, AllowMultiple: f.edit == nil})
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			f.err = err.Error()
		} else if len(paths) > 0 {
			f.paths = paths
			f.err = ""
		}
	case hitKubeImport, hitKubeNameContexts:
		if f.method != 0 {
			return
		}
		if f.edit != nil && f.source == 1 && f.original.Bearer == nil && f.loadedConfig != "" && f.loadedConfig == f.config.value() {
			s.saveEditedKubeConfig(f, f.original)
			return
		}
		if f.source == 1 {
			if f.config.value() == "" {
				f.err = m.EnterConfig
				return
			}
			f.err = ""
			s.importKubeConfigs([]string{""}, f.config.value(), f.alias.value(), id == hitKubeNameContexts)
			return
		}
		paths := f.paths
		if len(paths) == 0 {
			paths = []string{""}
		}
		f.err = ""
		s.importKubeConfigs(paths, "", f.alias.value(), id == hitKubeNameContexts)
	case hitKubeTokenSave:
		if f.method == 1 {
			s.saveKubeBearer(f)
		}
	case hitKubeAdvanced:
		f.advanced = !f.advanced
	case hitKubeCATrust, hitKubeTokenFile:
		title := m.ChooseCA
		if id == hitKubeTokenFile {
			title = m.ChooseToken
		}
		paths, err := s.options.OpenFiles(app.OpenFileOptions{Title: title, ShowHiddenFiles: true})
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil {
			f.err = err.Error()
			break
		}
		if len(paths) == 0 {
			break
		}
		path, err := filepath.Abs(paths[0])
		if err != nil {
			f.err = err.Error()
			break
		}
		f.clearError()
		if id == hitKubeCATrust {
			f.ca.SetText(path)
		} else {
			f.tokenFile = path
			f.token.SetText("")
		}
	case hitKubeTokenPaste:
		f.tokenFile = ""
	}
}

func (s *State) saveKubeBearer(f *kubeAddForm) {
	m := s.messages.Kubernetes
	b := &kube.BearerConfig{Server: strings.TrimRight(f.server.value(), "/"), CAFile: f.ca.value(), TokenFile: f.tokenFile}
	token := f.token.value()
	p := savedKubeProfile{Context: f.name.value(), Alias: f.alias.value(), DefaultNamespace: f.namespace.value(), Bearer: b}
	f.clearError()
	switch {
	case p.Context == "":
		f.fail(&f.name, m.NeedName)
		return
	case !b.ValidServer():
		f.fail(&f.server, m.NeedHTTPS)
		return
	case len(validation.IsDNS1123Label(p.DefaultNamespace)) != 0:
		f.fail(&f.namespace, m.NeedNamespace)
		return
	case b.CAFile != "" && !filepath.IsAbs(b.CAFile):
		f.fail(&f.ca, m.NeedCAPath)
		return
	case b.TokenFile == "" && ((token == "" && !f.canKeepToken(b.Server)) || strings.ContainsAny(token, " \t\r\n")):
		f.fail(&f.token, m.NeedToken)
		return
	}
	if f.edit != nil {
		p.ProfileID = f.edit.id
	} else {
		bindKubeProfile(&p, s.kubernetes.profiles())
		if old := s.kubernetes.find(p.key()); old != nil && p.Alias == "" {
			p.Alias = old.profile.Alias
		}
	}
	s.persistKubeConnection(f, p, token)
}

func (f *kubeAddForm) clearError() {
	if f.invalid != nil {
		f.invalid.Invalid = false
		f.invalid = nil
	}
	f.err = ""
}
func (f *kubeAddForm) fail(field *kubeInput, message string) {
	f.invalid = field
	field.Invalid = true
	f.err = message
}

func (s *State) declareKubeAddDialog(c ui.C) {
	f, m := s.kubernetes.addForm, s.messages.Kubernetes
	if f == nil {
		return
	}
	busy := s.kubernetes.importJob.done != nil
	body := float32(252)
	if f.source == 1 {
		body = 356
	}
	if f.method == 1 {
		body = 328
		if f.advanced {
			body += 62
		}
	}
	body += 62
	if f.review != nil {
		body = min(float32(388), float32(128+86*len(f.names)))
	}
	if f.err != "" {
		body += 46
	}
	if len(f.paths) > 1 && f.method == 0 {
		body += 36
	}
	title := m.NewCluster
	if f.edit != nil {
		title = m.EditConnection
	}
	dialog := ui.Dialog(c, ui.DialogSpec{
		Title: title, Width: 556, Height: dialogContentHeight(c.Canvas(), *c.Theme(), dialogViewport(c), 556, "", body),
		Layer: dialogLayer, Scope: dialogScope, CloseID: hitKubeTokenCancel,
	})
	dialog.Body(func() {
		if f.review != nil && f.edit != nil {
			ids := slices.Sorted(maps.Keys(f.review.profiles))
			ui.Text(c, m.Context).Weight(gfx.WeightSemibold)
			ui.Combobox(c, &f.contextID, ids, func(id string) string { return f.review.profiles[id].Context }, m.Context).FillWidth()
			if f.err != "" {
				ui.Wrap(c, f.err).Color(s.pal.danger)
			}
			return
		}
		if f.review != nil {
			ui.Text(c, m.ContextNames).Weight(gfx.WeightSemibold)
			ui.Scroll(c).Grow(1).Basis(0).FillWidth().Scrollbars().Children(func() {
				ui.Column(c).FillWidth().Gap(10).Children(func() {
					for i, row := range f.names {
						p := row.profile
						ui.Column(c).FillWidth().Gap(3).Children(func() {
							ui.Text(c, p.Context).Weight(gfx.WeightSemibold).Ellipsis().EllipsisTooltip(true)
							ui.Text(c, p.sourceLabel()).Color(s.pal.muted).FontSize(11).Ellipsis().EllipsisTooltip(true)
							ui.TextField(c, &row.alias.Field, m.Alias+" · "+p.Context, p.Context, ui.WithID(hitKubeContextAlias.At(i)), ui.MaxLength(displayNameMaxRunes)).FillWidth()
						})
					}
					if f.err != "" {
						ui.Wrap(c, f.err).Color(s.pal.danger).FontSize(12)
					}
				})
			})
			return
		}
		before := f.method
		ui.Tabs(c, &f.method, []int{0, 1}, func(i int) string {
			if i == 0 {
				return "Kubeconfig"
			}
			return "Bearer Token"
		}).
			TabIcons(func(i int) gfx.Icon {
				if i == 0 {
					return lucideIcons[iconFile]
				}
				return lucideIcons[iconKey]
			}).
			FillWidth().Height(36).Shrink(0).Disabled(busy)
		if before != f.method {
			f.clearError()
		}
		ui.Scroll(c).FillWidth().Grow(1).Basis(0).Scrollbars().Children(func() {
			ui.Column(c).FillWidth().PadSides(14, 3, 6, 3).Gap(10).Children(func() {
				if f.method == 0 {
					s.declareKubeSource(c, f, busy)
				} else {
					s.declareKubeCredentials(c, f)
				}
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, m.Alias).FontSize(12).Weight(gfx.WeightSemibold)
					ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
						ui.TextField(c, &f.alias.Field, m.Alias, m.AliasHint, ui.WithID(hitKubeField.At(5)), ui.MaxLength(displayNameMaxRunes)).Grow(1).Basis(0).Disabled(busy)
						if f.method == 0 && f.edit == nil {
							ui.Button(c, m.ContextNames).Ghost().Small().Hit(hitKubeNameContexts, m.ContextNames).Disabled(busy)
						}
					})
				})
				if f.err != "" && f.invalid == nil {
					ui.Wrap(c, f.err).Color(s.pal.danger).FontSize(12)
				}
			})
		})
	})
	dialog.Footer(func() {
		label, id := m.Import, hitKubeImport
		if f.method == 1 {
			label, id = m.AddCluster, hitKubeTokenSave
		}
		if f.edit != nil {
			label = m.CommitEdit
		}
		if busy {
			label = m.Loading
		}
		s.dialogActionFooter(c, components.ButtonAction{ID: hitKubeTokenCancel, Label: s.messages.Cancel, Variant: components.ButtonOutline},
			components.ButtonAction{ID: id, Label: label, Variant: components.ButtonDefault, Disabled: busy})
	})
}

func (s *State) declareKubeSource(c ui.C, f *kubeAddForm, busy bool) {
	m, pal := s.messages.Kubernetes, s.pal
	before := f.source
	ui.Tabs(c, &f.source, []int{0, 1}, func(i int) string {
		if i == 1 {
			return m.PasteConfig
		}
		return m.ConfigSource
	}).FillWidth().Height(30).Shrink(0).Disabled(busy)
	if before != f.source {
		f.clearError()
	}
	if f.source == 1 {
		ui.TextArea(c, &f.config.Field, "Kubeconfig YAML", "apiVersion: v1").FillWidth().Height(186).Disabled(busy)
		ui.Wrap(c, m.Trust).FillWidth().FontSize(12).Color(pal.muted)
		return
	}
	title, detail := m.DefaultSource, f.defaultSource
	if len(f.paths) == 1 {
		title, detail = filepath.Base(f.paths[0]), f.paths[0]
	}
	if len(f.paths) > 1 {
		names := make([]string, len(f.paths))
		for i, path := range f.paths {
			names[i] = filepath.Base(path)
		}
		title, detail = fmt.Sprintf(m.FilesCount, len(f.paths)), strings.Join(names, ", ")
	}
	ui.Text(c, m.ConfigSource).Weight(gfx.WeightSemibold).FontSize(13)
	ui.Row(c).FillWidth().MinHeight(68).Border(1, pal.line).Radius(8).Pad(12).Items(ui.Center).Gap(10).Children(func() {
		ui.Row(c).Size(34, 34).Radius(8).Background(pal.accentSoft).Items(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
			ui.Icon(c, lucideIcons[iconFolderOpen]).Size(18, 18).Color(pal.accent)
		})
		ui.Column(c).Grow(1).Basis(0).Gap(3).Children(func() {
			ui.Text(c, title).Weight(gfx.WeightSemibold).Ellipsis()
			ui.Text(c, detail).FontSize(11).Color(pal.muted).Ellipsis()
		})
		ui.Button(c, m.Browse).Variant(components.ButtonOutline).Small().Hit(hitKubeOpen, m.Browse).Tooltip(detail).Disabled(busy)
	})
	if len(f.paths) > 0 {
		ui.Button(c, m.Default).Ghost().Small().Self(ui.Start).Hit(hitKubeDefault, m.Default).Disabled(busy)
	}
	ui.Row(c).FillWidth().Gap(7).Children(func() {
		ui.Icon(c, lucideIcons[iconShield]).Size(14, 14).Color(pal.muted).Shrink(0)
		ui.Wrap(c, m.Trust).Grow(1).FontSize(12).Color(pal.muted)
	})
}

func (s *State) kubeField(c ui.C, f *kubeAddForm, field *kubeInput, index int, label, placeholder string, action func()) {
	ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
		ui.Text(c, label).FontSize(12).Weight(gfx.WeightSemibold)
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			limit := 0
			switch field {
			case &f.name:
				limit = displayNameMaxRunes
			case &f.namespace:
				limit = validation.DNS1123LabelMaxLength
			}
			input := ui.TextField(c, &field.Field, label, placeholder, ui.WithID(hitKubeField.At(index)), ui.MaxLength(limit)).Grow(1).Basis(0)
			if input.Changed() && f.invalid == field {
				f.clearError()
			}
			if action != nil {
				action()
			}
		})
		if f.invalid == field {
			ui.Wrap(c, f.err).FontSize(12).Color(s.pal.danger)
		}
	})
}

func (s *State) declareKubeCredentials(c ui.C, f *kubeAddForm) {
	m := s.messages.Kubernetes
	ui.Row(c).FillWidth().Gap(12).Children(func() {
		s.kubeField(c, f, &f.name, 0, m.ClusterName, "production", nil)
		s.kubeField(c, f, &f.namespace, 1, m.Namespace, "default", nil)
	})
	ui.Row(c).FillWidth().Children(func() { s.kubeField(c, f, &f.server, 2, m.Server, "https://api.example.com:6443", nil) })
	if f.tokenFile == "" {
		ui.Row(c).FillWidth().Children(func() {
			hint := "••••••••"
			if f.canKeepToken(f.server.value()) {
				hint = m.KeepToken
			}
			s.kubeField(c, f, &f.token, 3, "Bearer Token", hint, func() {
				ui.Button(c, m.ChooseToken).Variant(components.ButtonOutline).Small().Hit(hitKubeTokenFile, m.ChooseToken)
			})
		})
	} else {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "Bearer Token").FontSize(12).Weight(gfx.WeightSemibold)
			ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, lucideIcons[iconFile]).Size(16, 16).Color(s.pal.muted)
				ui.Text(c, f.tokenFile).Grow(1).Ellipsis()
				ui.Button(c, m.ChooseToken).Variant(components.ButtonOutline).Small().Hit(hitKubeTokenFile, m.ChooseToken)
				ui.Button(c, m.PasteToken).Ghost().Small().Hit(hitKubeTokenPaste, m.PasteToken)
			})
		})
	}
	icon := iconChevronRight
	if f.advanced {
		icon = iconChevronDown
	}
	ui.Button(c, m.CustomCA).Ghost().Small().Self(ui.Start).Icon(lucideIcons[icon]).Hit(hitKubeAdvanced, m.CustomCA)
	if f.advanced {
		ui.Row(c).FillWidth().Children(func() {
			s.kubeField(c, f, &f.ca, 4, m.CAFile, "/path/to/ca.pem", func() {
				ui.Button(c, m.ChooseCA).Variant(components.ButtonOutline).Small().Hit(hitKubeCATrust, m.ChooseCA)
			})
		})
	}
}
