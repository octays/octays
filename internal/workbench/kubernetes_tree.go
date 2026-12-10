package workbench

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"octays/internal/kube"
)

var hitKubeChild = tree.Sub(kubeHits, tree.Name("workload-pod"))

type kubeBranch struct {
	job  kubeJob
	page kube.Page
}

type kubeTreeItem struct {
	row  kube.Row
	key  string
	leaf bool
}

func treeItem(parent string, row kube.Row) kubeTreeItem {
	key := row.UID
	if key == "" {
		key = row.KindGroup + ":" + row.Resource + ":" + row.Namespace + ":" + row.Name
	}
	return kubeTreeItem{key: parent + "/" + key, row: row}
}

func (k *kubeWorkspace) clearBranches() {
	k.matchesQuery = ""
	for _, b := range k.branches {
		b.job.stop()
	}
	k.branches = nil
	k.childRows = nil
}

func (s *State) selectKubeItem(k *kubeWorkspace, item kubeTreeItem) {
	row := item.row
	if row.KindGroup == "" {
		k.selectRow(row)
	} else {
		k.clearDetail()
		k.groupScope = row
		k.name.SetText("")
		k.query = ""
	}
	if item.leaf || !row.Expandable() {
		return
	}
	if k.branches[item.key] != nil {
		k.matchesQuery = ""
		for key, b := range k.branches {
			if key == item.key || strings.HasPrefix(key, item.key+"/") {
				b.job.stop()
				delete(k.branches, key)
			}
		}
		return
	}
	if k.branches == nil {
		k.branches = make(map[string]*kubeBranch)
	}
	b := &kubeBranch{}
	k.branches[item.key] = b
	s.loadKubeBranch(k, b, row)
}

func (s *State) loadKubeBranch(k *kubeWorkspace, b *kubeBranch, row kube.Row) {
	profile, store, known, previous := k.profile, s.secrets.vault, k.namespaceNames(), b.page
	startKubeJob(&b.job, s.options.Invalidate, func(ctx context.Context) (kube.Page, error) {
		client, err := profile.connect(store)
		if err != nil {
			return kube.Page{}, err
		}
		return client.Children(ctx, row, previous, known)
	}, func(page kube.Page) {
		page.Rows = append(previous.Rows, page.Rows...)
		b.page = page
		k.matchesQuery = ""
	})
}

func (s *State) declareKubeTree(c ui.C, k *kubeWorkspace) {
	k.childRows = k.childRows[:0]
	if k.query != "" {
		for i, row := range k.matches {
			s.declareKubeTreeRow(c, k, kubeTreeItem{row: row, leaf: true}, hitKubeMatch.At(i), 0)
		}
		return
	}
	for i, r := range k.page.Rows {
		s.declareKubeBranch(c, k, treeItem("", r), hitKubeRow.At(i), 0)
	}
}

func (s *State) declareKubeBranch(c ui.C, k *kubeWorkspace, item kubeTreeItem, id gfx.ID, depth int) {
	row := item.row
	s.declareKubeTreeRow(c, k, item, id, depth)
	b := k.branches[item.key]
	if b == nil {
		return
	}
	m := s.messages.Kubernetes
	s.kubeJobStatus(c, &b.job)
	if b.page.Scoped != nil {
		ui.Wrap(c, m.LimitedScope).Color(s.pal.muted).FontSize(12)
	}
	if b.job.err == nil && b.job.done == nil && len(b.page.Rows) == 0 && !b.page.HasNext() {
		label := m.EmptyScope
		if row.CanExpandPods() {
			label = m.NoWorkloadPods
		}
		ui.Text(c, label).Color(s.pal.muted).FontSize(12).PadX(24)
	}
	for _, r := range b.page.Rows {
		child := treeItem(item.key, r)
		child.leaf = row.Related != nil
		id := hitKubeChild.At(len(k.childRows))
		k.childRows = append(k.childRows, child)
		s.declareKubeBranch(c, k, child, id, depth+1)
	}
	if b.page.HasNext() && ui.Button(c, m.Next).Small().Ghost().Disabled(b.job.done != nil).Clicked() {
		s.loadKubeBranch(k, b, row)
	}
}

func (state *State) declareKubeTreeRow(c ui.C, k *kubeWorkspace, item kubeTreeItem, id gfx.ID, depth int) {
	row := item.row
	child := depth > 0
	label := row.Name
	if (k.allNamespaces || ((child || k.query != "") && kube.ClusterScoped(k.resource))) && row.Namespace != "" && row.KindGroup == "" {
		label = row.Namespace + "/" + label
	}
	if k.resource == "workloads" && !child {
		label = row.Kind + " · " + label
	}
	if row.KindGroup == "" {
		state.kubeRowMenuOn(c.Canvas(), id, k, row)
	}
	ui.Button(c, label).Ghost().Hit(id, label).Pad(0).FillWidth().Height(40).Children(func() {
		cell := ui.Row(c).Fill().PadSides(0, 8, 0, 8).Items(ui.Center).Radius(5)
		if child {
			cell.PadSides(0, 8, 0, 8+float32(depth)*18)
		}
		if row.Name == k.selected.Name && row.Namespace == k.selected.Namespace && row.Resource == k.selected.Resource {
			cell.Background(state.pal.accentSoft)
		}
		cell.Children(func() {
			if !item.leaf && row.Expandable() {
				icon := iconChevronRight
				if k.branches[item.key] != nil {
					icon = iconChevronDown
				}
				ui.Icon(c, lucideIcons[icon]).Size(14, 14).Shrink(0).Color(state.pal.muted).MarginSides(0, 5, 0, 0)
			}
			if pod := row.Pod; pod != nil && (child || k.resource == "pods") {
				state.kubePodCells(c, label, pod.Status, fmt.Sprintf("%d/%d", pod.Ready, pod.Total), strconv.Itoa(pod.Restarts), false)
			} else {
				ui.Text(c, label).Grow(1).Basis(0).MinWidth(0).Ellipsis().EllipsisTooltip(true)
				width := float32(kubeStatusWidth)
				if state.showKubePodCounts() {
					width += kubeReadyWidth + kubeRestartsWidth
				}
				ui.Text(c, row.Detail).Width(width).Shrink(0).FontSize(12).Color(state.pal.muted).Ellipsis()
			}
		})
	})
}
