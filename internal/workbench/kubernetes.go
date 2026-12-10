package workbench

import (
	"context"
	"slices"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"octays/internal/kube"
)

var kubeHits = tree.Feature("kubernetes")
var (
	hitKubeDefault     = tree.ID(kubeHits, "default")
	hitKubeOpen        = tree.ID(kubeHits, "open")
	hitKubeList        = tree.ID(kubeHits, "list")
	hitKubeNext        = tree.ID(kubeHits, "next")
	hitKubeGet         = tree.ID(kubeHits, "get")
	hitKubeFollow      = tree.ID(kubeHits, "follow-logs")
	hitKubeStopFollow  = tree.ID(kubeHits, "stop-follow")
	hitKubeRestartPod  = tree.ID(kubeHits, "restart-pod")
	hitKubePrevious    = tree.ID(kubeHits, "previous")
	hitKubeResource    = tree.Sub(kubeHits, tree.Name("resource"))
	hitKubeCluster     = tree.Sub(kubeHits, tree.Name("cluster"))
	hitKubeAliasCancel = tree.ID(kubeHits, "cancel-rename")
	hitKubeAlias       = tree.ID(kubeHits, "alias")
	hitKubeRename      = tree.ID(kubeHits, "rename-cluster")
	hitKubeRemove      = tree.ID(kubeHits, "remove-cluster")
	hitKubeRow         = tree.Sub(kubeHits, tree.Name("row"))
)

var hitKubeSection = tree.Sub(kubeHits, tree.Name("section"))
var kubeResources = func() []string {
	resources := []string{"pods", "deployments", "services", "events", "workloads"}
	for _, group := range kube.Catalog {
		for _, r := range group {
			if !slices.Contains(resources, r.Name) {
				resources = append(resources, r.Name)
			}
		}
	}
	return resources
}()

func kubeSection(resource string) int {
	for i, group := range kube.Catalog {
		for _, r := range group {
			if r.Name == resource {
				return i
			}
		}
	}
	return 0
}

func (s *State) switchKubeResource(k *kubeWorkspace, resource string) {
	if k.resource == resource {
		return
	}
	k.resource = resource
	k.clearList()
	s.kubernetes.menu = kubeMenu{}
	s.readKubeResource(false, false)
	s.save()
}

type kubeInput struct{ ui.Field }

func (f *kubeInput) value() string { return strings.TrimSpace(f.Text()) }

// Each operation owns its return channel. Detaching that channel prevents an
// old result from being applied, including when cancellation races completion.
type kubeJob struct {
	cancel context.CancelFunc
	done   <-chan func()
	err    error
}

func (j *kubeJob) stop() {
	if j.cancel != nil {
		j.cancel()
	}
	*j = kubeJob{}
}
func (j *kubeJob) pump() {
	select {
	case apply := <-j.done:
		j.stop()
		apply()
	default:
	}
}

func startKubeJob[T any](j *kubeJob, invalidate func(), fetch func(context.Context) (T, error), apply func(T)) {
	j.stop()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan func(), 1)
	j.cancel, j.done = cancel, done
	go func() {
		value, err := fetch(ctx)
		if ctx.Err() != nil {
			return
		}
		done <- func() {
			j.err = err
			if err == nil {
				apply(value)
			}
		}
		if invalidate != nil {
			invalidate()
		}
	}()
}

type kubeWorkspace struct {
	writeNotice                string
	restartJob                 kubeJob
	groupScope                 kube.Row
	branches                   map[string]*kubeBranch
	childRows                  []kubeTreeItem
	query, matchesQuery        string
	matches                    []kube.Row
	earlierRows                []kube.Row
	clusterNavOpen             bool
	rename                     bool
	alias                      kubeInput
	profile                    savedKubeProfile
	id                         string
	started                    bool
	resource, containerChoice  string
	namespace, name, container kubeInput
	listJob, detailJob, logJob kubeJob
	resourceChoice             string
	nsPicker                   kubeNamespacePicker
	allNamespaces              bool
	transferJob                kubeJob
	downloadProgress           *kube.DownloadProgress
	filePath                   kubeInput
	transferred                bool
	page                       kube.Page
	listed                     bool
	selected                   kube.Row
	log                        string
	logLoaded                  bool
	logMode                    kubeLogMode
	logTail                    *kubeLogTail
	selection                  ui.TextSelectionState
}

func (k *kubeWorkspace) stop() {
	k.restartJob.stop()
	if k.transferJob.done != nil {
		k.clearTransfer()
	}
	k.stopReads()
}
func (k *kubeWorkspace) stopReads() {
	for uid, b := range k.branches {
		if b.job.done != nil {
			k.matchesQuery = ""
			b.job.stop()
			delete(k.branches, uid)
		}
	}
	k.nsPicker.job.stop()
	k.nsPicker.open = false
	if k.listJob.done != nil {
		k.listJob.stop()
		k.started = false
	}
	if k.detailJob.done != nil {
		k.detailJob.stop()
	}
	k.stopLogFollow()
	if k.logJob.done != nil {
		k.logJob.stop()
	}
}
func (k *kubeWorkspace) pump() {
	k.restartJob.pump()
	for _, b := range k.branches {
		b.job.pump()
	}
	k.nsPicker.job.pump()
	k.listJob.pump()
	k.detailJob.pump()
	k.logJob.pump()
	k.pumpLogTail()
	k.transferJob.pump()
}
func (k *kubeWorkspace) clearLog() {
	k.logJob.stop()
	k.logTail = nil
	k.log = ""
	k.logLoaded = false
	k.selection = ui.TextSelectionState{}
}
func (k *kubeWorkspace) clearDetail() {
	k.detailJob.stop()
	k.clearContainer()
	k.selected = kube.Row{}
	k.container.SetText("")
}
func (k *kubeWorkspace) clearList() {
	k.query, k.matches, k.earlierRows = "", nil, nil
	k.groupScope = kube.Row{}
	k.writeNotice = ""
	k.clearBranches()
	k.started = false
	k.listJob.stop()
	k.page = kube.Page{}
	k.listed = false
	k.clearDetail()
	k.name.SetText("")
}

func (state *State) readKubeResource(named, next bool) {
	k := state.kubernetes.active
	if k == nil {
		return
	}
	store := state.secrets.vault
	profile, ns, resource := k.profile, k.listNamespace(), k.resource
	all := k.allNamespaces
	known := k.namespaceNames()
	var previous kube.Page
	if next {
		previous = k.page
	}
	extend := next && k.query != ""
	job := &k.listJob
	var custom *kube.Resource
	name := ""
	if named {
		target, ok := k.namedTarget()
		if !ok {
			return
		}
		ns, name, resource, custom = target.Namespace, target.Name, target.Resource, target.Custom
		job = &k.detailJob
	} else if !next {
		k.started = true
		k.earlierRows = nil
		k.clearBranches()
		k.page = kube.Page{}
		k.listed = false
	}
	startKubeJob(job, state.options.Invalidate, func(ctx context.Context) (kube.Page, error) {
		client, err := profile.connect(store)
		if err != nil {
			return kube.Page{}, err
		}
		if custom != nil {
			return client.ReadCustom(ctx, *custom, ns, name, "")
		}
		if resource == "workloads" {
			return client.Workloads(ctx, ns, previous, known)
		}
		if all && !named && !kube.ClusterScoped(resource) {
			return client.ReadAll(ctx, resource, previous, known)
		}
		return client.Read(ctx, ns, resource, name, previous.Next)
	}, func(page kube.Page) {
		if named {
			if len(page.Rows) > 0 {
				row := page.Rows[0]
				row.Resource = resource
				if row.Namespace == "" && !kube.ClusterScoped(resource) && (custom == nil || !custom.Cluster) {
					row.Namespace = ns
				}
				k.selectRow(row)
			}
			return
		}
		if next {
			if extend {
				page.Rows = append(previous.Rows, page.Rows...)
			} else {
				k.earlierRows = append(k.earlierRows, previous.Rows...)
			}
			page.Partial = page.Partial || previous.Partial || previous.Scoped != nil
		}
		k.page = page
		k.matchesQuery = ""
		k.listed = true
	})
}

func (k *kubeWorkspace) selectRow(row kube.Row) {
	if row.Resource != k.groupScope.KindGroup || row.Namespace != k.groupScope.Namespace {
		k.groupScope = kube.Row{}
	}
	k.detailJob.stop()
	if k.selected.Name != row.Name || k.selected.Namespace != row.Namespace || k.selected.Resource != row.Resource || k.selected.UID != row.UID {
		k.clearContainer()
		k.container.SetText("")
	}
	k.selected = row
	if k.query == "" {
		k.name.SetText(row.Name)
	}
	if len(row.Containers) > 0 && !slices.Contains(row.Containers, k.container.value()) {
		k.container.SetText(row.Containers[0])
		k.clearContainer()
	}
	k.containerChoice = k.container.value()
}
func (state *State) clickKubernetes(id gfx.ID) bool {
	if state.activeSection != sectionKubernetes || state.modal != modalNone || !tree.Within(id.Scope(), kubeHits) {
		return false
	}
	catalog := &state.kubernetes
	if id == hitKubeAdd {
		state.openKubeAdd()
		return true
	}
	if i, ok := id.In(hitKubeCluster); ok && i >= 0 && i < len(catalog.clusters) {
		state.activateKubeCluster(catalog.clusters[i])
		return true
	}
	k := catalog.active
	if k == nil {
		return false
	}
	switch id {
	case hitKubeCreate, hitKubeEdit:
		state.openKubeEditor(k, id == hitKubeEdit)
	case hitKubeEditConnection:
		state.openKubeConnectionEditor(k)
	case hitKubeMore:
		catalog.menu = kubeMenu{open: !catalog.menu.open || !catalog.menu.anchored, anchored: true, cluster: k}
	case hitKubeRestartPod:
		state.confirmKubePodRestart(k)
	case hitKubeTerminal:
		state.openKubeTerminal(k)
	case hitKubeUpload, hitKubeDownload:
		state.transferKubeFile(k, id == hitKubeUpload)
	case hitKubeCancelTransfer:
		k.clearTransfer()
	case hitKubeAliasCancel:
		k.rename = false
	case hitKubeRename:
		if k.rename {
			k.profile.Alias = k.alias.value()
			k.rename = false
			state.save()
		} else {
			k.alias.SetText(k.profile.Alias)
			k.rename = true
		}
	case hitKubeRemove:
		state.removeKubeCluster(k)
	case hitKubeList:
		state.readKubeResource(false, false)
		state.save()
	case hitKubeNext:
		if k.page.HasNext() && k.listJob.done == nil {
			state.readKubeResource(false, true)
		}
	case hitKubeGet:
		state.readKubeResource(true, false)
	case hitKubeFollow:
		state.readKubeLog(kubeLogFollowing)
	case hitKubeStopFollow:
		k.stopLogFollow()
	case hitKubePrevious:
		state.readKubeLog(kubeLogPrevious)
	default:
		if i, ok := id.In(hitKubeSection); ok && i >= 0 && i < len(kube.Catalog) {
			if i == kubeSection("nodes") {
				k.clusterNavOpen = !k.clusterNavOpen
				if !k.clusterNavOpen || kubeSection(k.resource) == i {
					return true
				}
			} else {
				k.clusterNavOpen = false
			}
			resource := kube.Catalog[i][0].Name
			if i == 0 {
				resource = "workloads"
			}
			state.switchKubeResource(k, resource)
			return true
		}
		if i, ok := id.In(hitKubeResource); ok && i >= 0 && i < len(kubeResources) {
			state.switchKubeResource(k, kubeResources[i])
			return true
		}
		if i, ok := id.In(hitKubeChild); ok && i >= 0 && i < len(k.childRows) {
			state.selectKubeItem(k, k.childRows[i])
			return true
		}
		if i, ok := id.In(hitKubeMatch); ok && i >= 0 && i < len(k.matches) {
			k.selectRow(k.matches[i])
			return true
		}
		if i, ok := id.In(hitKubeRow); ok && i >= 0 && i < len(k.page.Rows) {
			state.selectKubeItem(k, treeItem("", k.page.Rows[i]))
		}
	}
	return true
}

func (state *State) kubeJobStatus(c ui.C, j *kubeJob) {
	m := state.messages.Kubernetes
	if j.err != nil {
		label := j.err.Error()
		if apierrors.IsForbidden(j.err) {
			label = m.Forbidden + " " + label
		}
		ui.Wrap(c, label).Color(state.pal.danger).FontSize(12)
	} else if j.done != nil {
		ui.Text(c, m.Loading).Color(state.pal.muted)
	}
}

func kubeString(s string) string { return s }

func (state *State) declareKubernetes(c ui.C) {
	catalog, m := &state.kubernetes, state.messages.Kubernetes
	ui.Column(c).Fill().Pad(14).Gap(8).Children(func() {
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "Kubernetes").FontSize(20).Weight(gfx.WeightSemibold).Grow(1)
			if len(catalog.clusters) > 0 {
				ui.Button(c, m.NewCluster).Icon(lucideIcons[iconPlus]).Hit(hitKubeAdd, m.NewCluster)
			}
		})
		if state.modal != modalKubeAdd {
			state.kubeJobStatus(c, &catalog.importJob)
		}
		if len(catalog.clusters) == 0 {
			ui.Column(c).Fill().Gap(12).Items(ui.Center).Justify(ui.Center).Children(func() {
				ui.Row(c).Size(56, 56).Items(ui.Center).Justify(ui.Center).Radius(14).Background(state.pal.accentSoft).Children(func() { ui.Icon(c, lucideIcons[iconGlobe]).Size(28, 28).Color(state.pal.accent) })
				ui.Text(c, m.FirstCluster).FontSize(20).Weight(gfx.WeightSemibold)
				ui.Text(c, m.EmptyHint).Color(state.pal.muted)
				ui.Button(c, m.NewCluster).Icon(lucideIcons[iconPlus]).Hit(hitKubeAdd, m.NewCluster)
			})
			return
		}
		ui.Row(c).FillWidth().Grow(1).Gap(12).Children(func() {
			ui.Column(c).Width(min(200, state.catalogSectionBounds().Width*.23)).FillHeight().Pad(8).Radius(8).Background(state.pal.surface).Border(1, state.pal.line).Gap(5).Children(func() {
				ui.Text(c, m.Clusters).Weight(gfx.WeightSemibold)
				ui.Scroll(c).FillWidth().Grow(1).Basis(0).Scrollbars().Children(func() {
					for i, cluster := range catalog.clusters {
						title := cluster.profile.title()
						button := ui.Button(c, title).Ghost().Hit(hitKubeCluster.At(i), title).FillWidth().Height(46)
						state.kubeRowMenuOn(c.Canvas(), hitKubeCluster.At(i), cluster, kube.Row{})
						button.Children(func() {
							row := ui.Row(c).Fill().Radius(6).Items(ui.Center).PadSides(0, 9, 0, 9).Gap(8)
							if cluster == catalog.active {
								row.Background(state.pal.accentSoft)
							}
							row.Children(func() {
								ui.Icon(c, lucideIcons[iconGlobe]).Size(15, 15).Color(state.pal.accent).Shrink(0)
								ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
									ui.Text(c, title).Weight(gfx.WeightSemibold).Ellipsis().EllipsisTooltip(true)
									ui.Text(c, cluster.profile.shortSource()).FontSize(11).Ellipsis().EllipsisTooltip(true).Color(state.pal.muted)
								})
							})
						})
					}
				})
				ui.Column(c).FillWidth().HeightPercent(40).Shrink(0).Gap(5).Children(func() {
					ui.Text(c, m.Resource).Color(state.pal.muted).FontSize(11).MarginSides(8, 0, 2, 4)
					ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Children(func() {
						for i, title := range m.Sections {
							btn := ui.Button(c, title).Ghost().Hit(hitKubeSection.At(i), title).FillWidth().Height(30)
							btn.Children(func() {
								row := ui.Row(c).Fill().PadX(8).Gap(8).Items(ui.Center).Radius(5)
								active := catalog.active != nil && kubeSection(catalog.active.resource) == i
								if active {
									row.Background(state.pal.accentSoft)
								}
								row.Children(func() {
									ui.Icon(c, lucideIcons[[...]uint8{iconDocker, iconGlobe, iconSliders, iconHardDrive, iconKey, iconHosts}[i]]).Size(14, 14).Color(state.pal.muted)
									ui.Text(c, title).FontSize(13).Grow(1).Ellipsis()
									if i == kubeSection("nodes") && catalog.active != nil {
										icon := iconChevronRight
										if catalog.active.clusterNavOpen {
											icon = iconChevronDown
										}
										ui.Icon(c, lucideIcons[icon]).Size(12, 12)
									}
								})
							})
							if i == kubeSection("nodes") && catalog.active != nil && catalog.active.clusterNavOpen {
								for _, kind := range kube.Catalog[i] {
									label := kube.Label(kind.Name)
									btn := ui.Button(c, label).Small().Hit(hitKubeResource.At(slices.Index(kubeResources, kind.Name)), label).FillWidth().Height(26)
									if kind.Name != catalog.active.resource {
										btn.Ghost()
									}
								}
							}
						}
					})
				})
			})
			if k := catalog.active; k != nil {
				ui.Column(c).Grow(1).Basis(0).Gap(8).FillHeight().Children(func() { state.declareKubeCluster(c, k) })
			}
		})
	})
	if !catalog.menu.anchored {
		state.declareKubeMenu(c, ui.Box{})
	}
}

func (state *State) declareKubeCluster(c ui.C, k *kubeWorkspace) {
	m := state.messages.Kubernetes
	ui.Column(c).Fill().Gap(8).Children(func() {
		ui.Row(c).Items(ui.Center).Gap(8).Children(func() {
			if k.rename {
				alias := ui.TextField(c, &k.alias.Field, m.Alias, k.profile.Context, ui.WithID(hitKubeAlias), ui.MaxLength(displayNameMaxRunes)).Grow(1)
				if alias.Submitted() {
					c.After(func() {
						if state.kubernetes.active == k && k.rename {
							state.clickKubernetes(hitKubeRename)
						}
					})
				}
				ui.Button(c, state.messages.Cancel).Ghost().Hit(hitKubeAliasCancel, state.messages.Cancel).Small()
				ui.Button(c, m.SaveAlias).Hit(hitKubeRename, m.SaveAlias).Small()
			} else {
				ui.Text(c, k.profile.title()).Weight(gfx.WeightSemibold).FontSize(16).Grow(1).Basis(0).MinWidth(0).Ellipsis().EllipsisTooltip(true)
			}
			anchor := ui.Button(c, m.ClusterActions).Icon(lucideIcons[iconEllipsis]).Ghost().IconOnly().Size(32, 30).Hit(hitKubeMore, m.ClusterActions).Tooltip(m.ClusterActions)
			if state.kubernetes.menu.anchored {
				state.declareKubeMenu(c, anchor)
			}
		})
		ui.Wrap(c, k.profile.Context+"  ·  "+k.profile.sourceLabel()).Color(state.pal.muted).FontSize(11)
		group := kubeSection(k.resource)
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			if !kube.ClusterScoped(k.resource) {
				ui.Text(c, m.Namespace).FontSize(12).Color(state.pal.muted)
				state.declareKubeNamespaces(c, k)
			}
			options := []string{}
			if group == 0 {
				options = append(options, "workloads")
			}
			for _, r := range kube.Catalog[group] {
				options = append(options, r.Name)
			}
			k.resourceChoice = k.resource
			box := ui.Combobox(c, &k.resourceChoice, options, func(v string) string {
				if v == "workloads" {
					return m.AllWorkloads
				}
				return kube.Label(v)
			}, m.Resource).Grow(1)
			if box.Changed() {
				state.switchKubeResource(k, k.resourceChoice)
			}
			ui.Button(c, m.NewObject).Small().Icon(lucideIcons[iconPlus]).Hit(hitKubeCreate, m.NewObject)
			ui.Button(c, m.Load).Icon(lucideIcons[iconRefresh]).Ghost().IconOnly().Tooltip(m.Load).Hit(hitKubeList, m.Load)
			if k.page.HasNext() {
				ui.Button(c, m.Next).Small().Hit(hitKubeNext, m.Next).Disabled(k.listJob.done != nil)
			}
		})
		if k.nsPicker.job.err != nil && !kube.ClusterScoped(k.resource) {
			if apierrors.IsForbidden(k.nsPicker.job.err) {
				ui.Text(c, m.NamespaceLimited).FontSize(11).Color(state.pal.muted)
			} else {
				state.kubeJobStatus(c, &k.nsPicker.job)
			}
		}
		if k.writeNotice != "" {
			ui.Text(c, k.writeNotice).FontSize(12).Color(state.pal.success)
		}
		state.kubeJobStatus(c, &k.restartJob)
		state.kubeJobStatus(c, &k.listJob)
		if !kube.ClusterScoped(k.resource) && apierrors.IsForbidden(k.listJob.err) && k.nsPicker.job.err == nil {
			ui.Wrap(c, m.NamespaceLimited).FontSize(11).Color(state.pal.muted)
		}
		if k.page.Scoped != nil || k.page.Partial {
			ui.Wrap(c, m.LimitedScope).FontSize(12).Color(state.pal.muted)
		}
		ui.Row(c).FillWidth().Grow(1).Gap(16).Children(func() {
			ui.Column(c).Grow(3).Basis(0).Gap(4).Pad(8).Radius(7).Border(1, state.pal.line).Children(func() {
				state.declareKubeLookup(c, k)
				if k.query == "" && k.listed && len(k.page.Rows) == 0 && !k.page.HasNext() {
					empty := m.Empty
					if k.allNamespaces || kube.ClusterScoped(k.resource) {
						empty = m.EmptyScope
					}
					ui.Wrap(c, empty)
				}
				if k.resource == "pods" && len(k.page.Rows) > 0 {
					ui.Row(c).FillWidth().PadSides(0, 8, 0, 8).Children(func() { state.kubePodCells(c, m.Name, m.Status, m.Ready, m.Restarts, true) })
				}
				ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
					state.declareKubeTree(c, k)
				})
			})
			ui.Column(c).Grow(2).Basis(0).Gap(6).Pad(8).Radius(7).Background(state.pal.surface).Children(func() {
				state.kubeJobStatus(c, &k.detailJob)
				if k.selected.Name != "" {
					if k.query != "" {
						label := k.selected.Name
						if k.selected.Namespace != "" {
							label = k.selected.Namespace + "/" + label
						}
						ui.Wrap(c, label).Weight(gfx.WeightSemibold)
					}
					ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
						ui.Wrap(c, k.selected.Detail).Grow(1)
						if k.selected.CanRestartPod() {
							ui.Button(c, m.RestartPod).Small().Ghost().Hit(hitKubeRestartPod, m.RestartPod).Disabled(k.restartJob.done != nil)
						}
						ui.Button(c, m.EditObject).Small().Ghost().Icon(lucideIcons[iconPencil]).Hit(hitKubeEdit, m.EditObject)
					})
				}
				if !k.isPod() {
					return
				}
				if k.name.value() == "" {
					ui.Wrap(c, m.PickPod).Color(state.pal.muted)
					return
				}
				if len(k.selected.Containers) > 0 {
					before := k.container.value()
					k.containerChoice = before
					ui.Select(c, &k.containerChoice, k.selected.Containers, kubeString).Label(m.Container).FillWidth()
					if k.containerChoice != before {
						k.container.SetText(k.containerChoice)
						k.clearContainer()
					}
				} else {
					field := ui.TextField(c, &k.container.Field, m.Container, m.Container).FillWidth()
					if field.Changed() {
						k.clearContainer()
					}
				}
				following := k.logTail != nil
				ui.Row(c).Gap(4).Children(func() {
					_, ready := k.target()
					ui.Button(c, m.Terminal).Small().Hit(hitKubeTerminal, m.Terminal).Disabled(!ready)
					if following {
						ui.Button(c, m.StopFollow).Small().Hit(hitKubeStopFollow, m.StopFollow)
					} else {
						ui.Button(c, m.FollowLogs).Small().Hit(hitKubeFollow, m.FollowLogs)
					}
					ui.Button(c, m.Previous).Small().Hit(hitKubePrevious, m.Previous)
				})
				state.declareKubeFileActions(c, k)
				if !following {
					state.kubeJobStatus(c, &k.logJob)
				}
				if !k.logLoaded {
					return
				}
				title := m.Previous + "  ·  " + m.LogSnapshot
				if k.logMode == kubeLogFollowing {
					title = m.FollowEnded
					if following {
						title = m.FollowLogs
					}
				}
				ui.Text(c, title).Weight(gfx.WeightSemibold)
				if k.log == "" {
					if following {
						ui.Text(c, m.Loading)
					} else if k.logJob.err == nil {
						ui.Text(c, m.NoLogs)
					}
					return
				}
				ui.Scroll(c).FillWidth().Grow(1).Scrollbars().Follow(following).Children(func() {
					ui.TextSelectionArea(c, &k.selection).Children(func() { ui.Wrap(c, k.log).FontSize(12) })
				})
			})
		})
	})
}

const (
	kubeStatusWidth   = 80
	kubeReadyWidth    = 42
	kubeRestartsWidth = 50
)

func (s *State) showKubePodCounts() bool {
	return s.catalogSectionBounds().Width >= 850
}

func (s *State) kubePodCells(c ui.C, name, status, ready, restarts string, header bool) {
	color, statusColor := s.pal.text, s.pal.muted
	if header {
		color = s.pal.muted
	} else {
		switch status {
		case "Running", "Succeeded":
			statusColor = s.pal.success
		case "Failed":
			statusColor = s.pal.danger
		case "Pending":
			statusColor = s.pal.warning
		}
	}
	ui.Text(c, name).Grow(1).Basis(0).MinWidth(0).FontSize(12).Color(color).Ellipsis().EllipsisTooltip(!header)
	ui.Text(c, status).Width(kubeStatusWidth).Shrink(0).FontSize(12).Color(statusColor).Ellipsis()
	if !s.showKubePodCounts() {
		return
	}
	ui.Text(c, ready).Width(kubeReadyWidth).Shrink(0).FontSize(12).Color(s.pal.muted).Ellipsis()
	ui.Text(c, restarts).Width(kubeRestartsWidth).Shrink(0).FontSize(12).Color(s.pal.muted).Ellipsis()
}
