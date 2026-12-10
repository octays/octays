package workbench

import (
	"slices"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"octays/internal/kube"
)

var (
	hitKubeMore        = tree.ID(kubeHits, "cluster-actions")
	hitKubeMenuDismiss = tree.ID(kubeHits, "menu-dismiss")
)

// Keep the identity under the pointer even when a list finishes refreshing.
type kubeMenu struct {
	open, anchored      bool
	at                  gfx.Point
	cluster             *kubeWorkspace
	namespace, resource string
	pod                 kube.Row
}

func (s *State) kubeRowMenuOn(canvas *gfx.Canvas, id gfx.ID, k *kubeWorkspace, pod kube.Row) {
	if canvas == nil || s.modal != modalNone {
		return
	}
	e, ok := canvas.PointerOn(id)
	if !ok || e.Kind != gfx.PointerDown || e.Button != gfx.PointerButtonSecondary {
		return
	}
	s.kubernetes.menu = kubeMenu{open: true, cluster: k, pod: pod, namespace: k.listNamespace(), resource: k.resource, at: gfx.Point{X: e.X, Y: e.Y}}
	canvas.Consume()
}

func (s *State) declareKubeMenu(c ui.C, anchor ui.Box) {
	menu := &s.kubernetes.menu
	if !menu.open {
		return
	}
	target := *menu
	k := target.cluster
	if s.modal != modalNone || s.kubernetes.find(k.id) != k || (target.pod.Name != "" && (k != s.kubernetes.active || k.resource != target.resource || k.listNamespace() != target.namespace)) {
		menu.open = false
		return
	}
	m := s.messages.Kubernetes
	var rows menuRows
	if target.pod.Name == "" {
		rows.add(components.ContextMenuItem{ID: hitKubeEditConnection, Label: m.EditConnection, Icon: lucideIcons[iconPencil]})
		rows.add(components.ContextMenuItem{ID: hitKubeRename, Label: m.Rename, Icon: lucideIcons[iconPencil]})
		rows.separate()
		rows.add(components.ContextMenuItem{ID: hitKubeRemove, Label: m.Remove, Icon: lucideIcons[iconTrash], Variant: components.ContextMenuItemDestructive})
	} else if target.pod.Pod != nil {
		for _, action := range []components.ContextMenuItem{
			{ID: hitKubeFollow, Label: m.FollowLogs, Icon: lucideIcons[iconFile]},
			{ID: hitKubePrevious, Label: m.Previous, Icon: lucideIcons[iconFileClock]},
			{ID: hitKubeTerminal, Label: m.Terminal, Icon: lucideIcons[iconTerminal], Disabled: len(target.pod.Containers) == 0},
		} {
			if len(target.pod.Containers) < 2 {
				rows.add(action)
				continue
			}
			rows.addSubmenu(action, func(sub *ui.MenuItems) {
				for _, name := range target.pod.Containers {
					if sub.Item(name).Clicked() {
						c.After(func() { s.chooseKubeMenu(target, action.ID, name) })
					}
				}
			})
		}
	}
	if target.pod.CanRestartPod() {
		rows.add(components.ContextMenuItem{ID: hitKubeRestartPod, Label: m.RestartPod, Icon: lucideIcons[iconRefresh], Disabled: k.restartJob.done != nil})
	}
	if target.pod.Name != "" {
		rows.add(components.ContextMenuItem{ID: hitKubeEdit, Label: m.EditObject, Icon: lucideIcons[iconPencil]})
	}
	choose := func(id gfx.ID) {
		container := ""
		if len(target.pod.Containers) == 1 {
			container = target.pod.Containers[0]
		}
		s.chooseKubeMenu(target, id, container)
	}
	items := func(items *ui.MenuItems) {
		title := k.profile.title()
		if target.pod.Name != "" {
			title = target.pod.Name
		}
		items.Label(title)
		items.Separator()
		rows.declare(c, items, choose)
	}
	ui.PopupLayer(c, dialogLayer)
	if target.anchored {
		ui.Menu(c, anchor, &menu.open, items)
	} else {
		trigger := ui.Slot(c).Absolute().Left(menu.at.X).Top(menu.at.Y).Size(0, 0).HitWith(hitKubeMenuDismiss, "", gfx.HitOptions{SkipFocus: true, SkipTab: true})
		ui.ContextMenuAt(c, trigger, &menu.open, menu.at, items)
	}
}

func (s *State) chooseKubeMenu(target kubeMenu, id gfx.ID, container string) {
	c := &s.kubernetes
	c.menu = kubeMenu{}
	k := target.cluster
	if s.activeSection != sectionKubernetes || s.modal != modalNone || c.find(k.id) != k {
		return
	}
	switch id {
	case hitKubeEditConnection:
		s.openKubeConnectionEditor(k)
	case hitKubeRemove:
		s.removeKubeCluster(k)
	case hitKubeRename:
		if c.active != k {
			s.activateKubeCluster(k)
		}
		k.alias.SetText(k.profile.title())
		k.rename = true
		s.pendingFocus = hitKubeAlias
	default:
		if c.active != k || k.resource != target.resource || k.listNamespace() != target.namespace {
			return
		}
		match := func(row kube.Row) bool {
			return row.Name == target.pod.Name && row.Namespace == target.pod.Namespace && row.Resource == target.pod.Resource && row.UID == target.pod.UID
		}
		var row kube.Row
		if index := slices.IndexFunc(k.page.Rows, match); index >= 0 {
			row = k.page.Rows[index]
		} else if index := slices.IndexFunc(k.earlierRows, match); index >= 0 {
			row = k.earlierRows[index]
		} else {
			for _, b := range k.branches {
				if index := slices.IndexFunc(b.page.Rows, match); index >= 0 {
					row = b.page.Rows[index]
					break
				}
			}
		}
		if row.Name == "" {
			return
		}
		if container != "" && !slices.Contains(row.Containers, container) {
			return
		}
		k.selectRow(row)
		if container != "" && k.container.value() != container {
			k.clearContainer()
			k.container.SetText(container)
		}
		s.clickKubernetes(id)
	}
}
