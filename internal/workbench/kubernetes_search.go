package workbench

import (
	"strings"

	"github.com/vivaui/viva/ui"
	"octays/internal/kube"
)

var hitKubeMatch = tree.Sub(kubeHits, tree.Name("name-match"))
var hitKubeName = tree.ID(kubeHits, "resource-name")

func (s *State) declareKubeLookup(c ui.C, k *kubeWorkspace) {
	m := s.messages.Kubernetes
	ui.Row(c).FillWidth().Gap(4).Children(func() {
		field := ui.TextField(c, &k.name.Field, m.Name, m.SearchName, ui.WithID(hitKubeName)).Grow(1).Basis(0).MinWidth(0)
		if field.Changed() {
			k.clearDetail()
			k.query = k.name.value()
		}
		k.collectNameMatches()
		_, ready := k.namedTarget()
		ui.Button(c, m.Get).Hit(hitKubeGet, m.Get).Disabled(!ready)
		if ready && field.Submitted() {
			c.After(func() {
				if s.kubernetes.active == k {
					s.clickKubernetes(hitKubeGet)
				}
			})
		}
	})
	if k.query == "" {
		return
	}
	if k.page.HasNext() && k.listJob.done == nil && k.listJob.err == nil {
		s.readKubeResource(false, true)
	}
	if len(k.matches) == 0 && k.listed && k.listJob.err == nil && !k.page.HasNext() {
		ui.Wrap(c, m.NoNameMatch).FontSize(12).Color(s.pal.muted)
	}
	if _, ready := k.namedTarget(); !ready && len(k.matches) == 0 && (k.resource == "workloads" || k.allNamespaces) {
		ui.Wrap(c, m.PickLookupScope).FontSize(12).Color(s.pal.muted)
	}
}

// Search the browsed resource type and the children the user already expanded.
// A Pod can appear under multiple controllers; show one result per API object.
func (k *kubeWorkspace) collectNameMatches() {
	if k.matchesQuery == k.query && k.query != "" {
		return
	}
	k.matchesQuery = k.query
	k.matches = k.matches[:0]
	if k.query == "" {
		return
	}
	ns, fragment, qualified := strings.Cut(strings.ToLower(k.query), "/")
	if !qualified {
		ns, fragment = "", ns
	}
	seen := make(map[[3]string]bool)
	var visit func(string, []kube.Row)
	visit = func(parent string, rows []kube.Row) {
		for _, row := range rows {
			key := [3]string{row.Namespace, row.Resource, row.Name}
			inGroup := k.groupScope.KindGroup == "" || (row.Resource == k.groupScope.KindGroup && row.Namespace == k.groupScope.Namespace)
			if !seen[key] && row.KindGroup == "" && inGroup && (!qualified || row.Namespace == ns) && strings.Contains(strings.ToLower(row.Name), fragment) {
				k.matches = append(k.matches, row)
				seen[key] = true
			}
			if len(k.branches) > 0 {
				item := treeItem(parent, row)
				if b := k.branches[item.key]; b != nil {
					visit(item.key, b.page.Rows)
				}
			}
		}
	}
	visit("", k.earlierRows)
	visit("", k.page.Rows)
}
