package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

type kubeHelmView struct {
	tab                int
	job, action        kubeJob
	rows               []helmEntry
	chart              string
	visibleCharts      int
	release, repo, url kubeInput
	values, notice     string
	limited            bool
}

func (s *State) loadKubeHelm(k *kubeWorkspace) {
	h := &k.helm
	tab, p, ns, store := h.tab, k.profile, k.listNamespace(), s.secrets.vault
	known := k.namespaceNames()
	h.visibleCharts = 40
	h.rows = nil
	h.limited = false
	k.started = true
	type result struct {
		rows    []helmEntry
		limited bool
	}
	startKubeJob(&h.job, s.options.Invalidate, func(ctx context.Context) (result, error) {
		var out result
		if tab != 0 {
			args := []string{"search", "repo", "--output", "json"}
			if tab == 2 {
				args = []string{"repo", "list", "--output", "json"}
			}
			data, err := runKubeHelm(ctx, nil, nil, args...)
			if err != nil && strings.Contains(strings.ToLower(err.Error()), "no repositories") {
				return out, nil
			}
			if err != nil {
				return out, err
			}
			err = json.Unmarshal(data, &out.rows)
			return out, err
		}
		rows, err := helmReleases(ctx, p, store, ns)
		if ns != "" || err == nil || !strings.Contains(strings.ToLower(err.Error()), "forbidden") {
			return result{rows: rows}, err
		}
		client, err := p.connect(store)
		if err != nil {
			return out, err
		}
		names, _ := client.Namespaces(ctx)
		names = append(names, known...)
		slices.Sort(names)
		out.limited = true
		for _, name := range slices.Compact(names) {
			batch, err := helmReleases(ctx, p, store, name)
			if err != nil && !strings.Contains(strings.ToLower(err.Error()), "forbidden") {
				return out, err
			}
			out.rows = append(out.rows, batch...)
		}
		return out, nil
	}, func(out result) { h.rows = out.rows; h.limited = out.limited })
}

const maxHelmReleaseName = 53

var helmReleaseName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

func (s *State) helmAction(k *kubeWorkspace, p *savedKubeProfile, label string, args ...string) {
	h := &k.helm
	if h.action.done != nil {
		return
	}
	store := s.secrets.vault
	h.notice = ""
	startKubeJob(&h.action, s.options.Invalidate, func(ctx context.Context) (struct{}, error) {
		_, err := runKubeHelm(ctx, p, store, args...)
		return struct{}{}, err
	}, func(_ struct{}) {
		h.notice = label + " · " + s.messages.Kubernetes.HelmSuccess
		if k.resource == "helm" && (p == nil || h.tab == 0) {
			s.loadKubeHelm(k)
		}
	})
}

func (s *State) declareKubeHelm(c ui.C, k *kubeWorkspace) {
	m, h := s.messages.Kubernetes, &k.helm
	ui.Row(c).Gap(6).Children(func() {
		for i, label := range []string{m.HelmReleases, m.ChartCatalog, m.Repositories} {
			button := ui.Button(c, label).Small()
			if h.tab != i {
				button.Ghost()
			}
			if button.Clicked() && h.tab != i {
				h.tab = i
				s.loadKubeHelm(k)
			}
		}
	})
	for _, job := range []*kubeJob{&h.job, &h.action} {
		if errors.Is(job.err, errHelmMissing) {
			ui.Wrap(c, m.HelmMissing).Color(s.pal.danger)
		} else {
			s.kubeJobStatus(c, job)
		}
	}
	if h.notice != "" {
		ui.Text(c, h.notice).Color(s.pal.success)
	}
	if h.limited {
		ui.Wrap(c, m.LimitedScope).FontSize(12)
	}
	if h.tab == 0 {
		if h.job.done == nil && h.job.err == nil && len(h.rows) == 0 {
			ui.Text(c, m.NoReleases).Color(s.pal.muted)
		}
		if len(h.rows) > 0 {
			ui.Row(c).FillWidth().Pad(6).Gap(10).Children(func() {
				ui.Text(c, m.ReleaseName).Grow(2).Basis(0).Color(s.pal.muted)
				ui.Text(c, m.Chart).Grow(2).Basis(0).Color(s.pal.muted)
				ui.Text(c, m.Status).Grow(1).Basis(0).Color(s.pal.muted)
			})
		}
		ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
			for _, r := range h.rows {
				ui.Row(c).FillWidth().Gap(10).Pad(6).Children(func() {
					ui.Text(c, r.Namespace+"/"+r.Name).Grow(2).Basis(0).Ellipsis()
					ui.Text(c, r.Chart).Grow(2).Basis(0).Ellipsis()
					ui.Text(c, r.Status).Grow(1).Basis(0).Color(s.pal.muted)
				})
			}
		})
		return
	}
	busy := h.action.done != nil
	if h.tab == 2 {
		ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
			ui.Column(c).Gap(10).Pad(12).FillWidth().Radius(8).Border(1, s.pal.line).Children(func() {
				for _, r := range h.rows {
					ui.Row(c).FillWidth().Gap(8).Children(func() { ui.Text(c, r.Name).Weight(600); ui.Text(c, r.URL).Color(s.pal.muted).Ellipsis() })
				}
				ui.Text(c, m.HelmRepoScope).FontSize(12).Color(s.pal.muted)
				ui.Row(c).Gap(4).Children(func() {
					ui.TextField(c, &h.repo.Field, m.RepositoryName, m.RepositoryName, ui.MaxLength(displayNameMaxRunes)).Grow(1)
					ui.TextField(c, &h.url.Field, m.RepositoryURL, m.RepositoryURL).Grow(2)
				})
				ui.Row(c).Gap(6).Children(func() {
					repo := h.repo.value()
					u, err := url.Parse(h.url.value())
					valid := err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && helmReleaseName.MatchString(repo)
					if ui.Button(c, m.AddRepo).Small().Disabled(busy || !valid).Clicked() && valid {
						s.helmAction(k, nil, repo, "repo", "add", repo, u.String())
					}
					if ui.Button(c, m.RefreshRepo).Small().Ghost().Disabled(busy).Clicked() {
						s.helmAction(k, nil, m.RefreshRepo, "repo", "update")
					}
				})
			})
		})
		return
	}
	ui.Row(c).Fill().Gap(10).Children(func() {
		ui.Column(c).Grow(1).Basis(0).FillHeight().Gap(8).Pad(10).Border(1, s.pal.line).Radius(7).Children(func() {
			names := make([]string, len(h.rows))
			for i, r := range h.rows {
				names[i] = r.Name
			}
			ui.Combobox(c, &h.chart, names, kubeString, m.Chart).FillWidth()
			if len(h.rows) == 0 && h.job.done == nil && h.job.err == nil {
				ui.Wrap(c, m.NoCharts).Color(s.pal.muted)
			}
			ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
				for _, chart := range h.rows[:min(h.visibleCharts, len(h.rows))] {
					btn := ui.Button(c, chart.Name).Ghost().FillWidth().Height(48)
					if btn.Clicked() {
						h.chart = chart.Name
					}
					btn.Children(func() {
						row := ui.Row(c).Fill().Gap(8).PadX(8).Radius(5).Items(ui.Center)
						if chart.Name == h.chart {
							row.Background(s.pal.accentSoft)
						}
						row.Children(func() {
							ui.Icon(c, lucideIcons[iconArchive]).Size(15, 15).Color(s.pal.accent)
							ui.Column(c).Grow(1).Basis(0).Children(func() {
								ui.Text(c, chart.Name).Weight(600).Ellipsis()
								ui.Text(c, chart.Description).FontSize(11).Color(s.pal.muted).Ellipsis()
							})
							ui.Text(c, chart.Version).FontSize(11).Color(s.pal.muted)
						})
					})
				}
				if h.visibleCharts < len(h.rows) && ui.Button(c, m.Next).Ghost().FillWidth().Clicked() {
					h.visibleCharts += 40
				}
			})
		})
		ui.Scroll(c).Grow(1).Basis(0).FillHeight().Scrollbars().Children(func() {
			ui.Column(c).FillWidth().Gap(9).Pad(12).Background(s.pal.surface).Radius(7).Children(func() {
				i := slices.IndexFunc(h.rows, func(row helmEntry) bool { return row.Name == h.chart })
				if i < 0 {
					ui.Wrap(c, m.PickChart).Color(s.pal.muted)
					return
				}
				chart := h.rows[i]
				version := chart.Version
				ui.Text(c, chart.Name).FontSize(16).Weight(600).Ellipsis()
				ui.Text(c, m.ChartVersion+" "+version).FontSize(12).Color(s.pal.muted)
				ui.Wrap(c, chart.Description)
				ui.Row(c).Gap(5).Children(func() {
					ui.TextField(c, &h.release.Field, m.ReleaseName, m.ReleaseName, ui.MaxLength(maxHelmReleaseName)).Grow(1)
					if ui.Button(c, m.ValuesFile).Ghost().Clicked() {
						// The native picker can repaint the window while its modal loop runs.
						c.After(func() {
							paths, err := s.options.OpenFiles(app.OpenFileOptions{Title: m.ValuesFile})
							if err == nil && len(paths) > 0 {
								h.values = paths[0]
							} else if err != nil && !errors.Is(err, app.ErrCanceled) {
								h.action.err = err
							}
						})
					}
					if h.values != "" {
						if ui.Button(c, filepath.Base(h.values)+" ×").Clicked() {
							h.values = ""
						}
					}
				})
				if k.allNamespaces {
					ui.Text(c, m.SelectScope).Color(s.pal.muted)
				}
				ui.Row(c).Gap(6).Children(func() {
					for i, label := range []string{m.InstallChart, m.UpgradeChart} {
						name := h.release.value()
						disabled := busy || version == "" || strings.HasPrefix(h.chart, "-") || k.listNamespace() == "" || !helmReleaseName.MatchString(name) || len(name) > maxHelmReleaseName
						btn := ui.Button(c, label).Disabled(disabled)
						if i == 1 {
							btn.Ghost()
						}
						if btn.Clicked() && !disabled {
							args := []string{[]string{"install", "upgrade"}[i], name, h.chart, "--version", version, "--namespace", k.listNamespace()}
							if h.values != "" {
								args = append(args, "--values", h.values)
							}
							profile := k.profile
							s.helmAction(k, &profile, k.listNamespace()+"/"+name, args...)
						}
					}
				})

			})
		})
	})
}
