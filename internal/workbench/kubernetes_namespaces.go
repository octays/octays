package workbench

import (
	"context"
	"slices"
	"strings"

	"github.com/vivaui/viva/ui"
	"k8s.io/apimachinery/pkg/util/validation"
	"octays/internal/kube"
)

type kubeNamespacePicker struct {
	choice             string
	open               bool
	discovered, manual []string
	job                kubeJob
}

func (k *kubeWorkspace) listNamespace() string {
	if k.allNamespaces {
		return ""
	}
	return k.namespace.value()
}

func (k *kubeWorkspace) isPod() bool {
	return k.resource == "pods" || k.selected.Resource == "pods"
}

func (k *kubeWorkspace) objectName() (string, string) {
	name := k.name.value()
	if k.query != "" && k.query == name && k.selected.Name != "" {
		return k.selected.Namespace, k.selected.Name
	}
	if name != "" && name == k.selected.Name && (k.selected.Namespace != "" || kube.ClusterScoped(k.selected.Resource) || k.selected.Custom != nil) {
		return k.selected.Namespace, name
	}
	if kube.ClusterScoped(k.resource) {
		return "", name
	}
	if !k.allNamespaces {
		return k.listNamespace(), name
	}
	if name == k.selected.Name {
		return k.selected.Namespace, name
	}
	ns, name, ok := strings.Cut(name, "/")
	if !ok {
		return "", ""
	}
	return ns, name
}

// Resolve the button and its GET against the same resource, including tree
// children whose kind and scope can differ from the current list.
func (k *kubeWorkspace) namedTarget() (kube.Row, bool) {
	name := k.name.value()
	if name == "" {
		return kube.Row{}, false
	}
	if row := k.selected; (row.Name == name || k.query == name) && row.Resource != "" {
		return row, row.Namespace != "" || kube.ClusterScoped(row.Resource) || (row.Custom != nil && row.Custom.Cluster)
	}
	if k.query == name && len(k.matches) > 0 {
		_, exact, qualified := strings.Cut(name, "/")
		if !qualified {
			exact = name
		}
		if exact == "" {
			return kube.Row{}, false
		}
		var found kube.Row
		for _, row := range k.matches {
			if row.Name == exact {
				if found.Resource != "" {
					return kube.Row{}, false
				}
				found = row
			}
		}
		if found.Resource != "" {
			return found, true
		}
		if len(k.matches) == 1 && !k.page.HasNext() && k.listJob.done == nil && k.listJob.err == nil {
			return k.matches[0], true
		}
		return kube.Row{}, false
	}
	resource, ns := k.resource, k.listNamespace()
	if group := k.groupScope; group.KindGroup != "" {
		resource, ns = group.KindGroup, group.Namespace
	}
	if kube.ClusterScoped(resource) {
		return kube.Row{Resource: resource, Name: name}, !strings.Contains(name, "/")
	}
	if prefix, object, qualified := strings.Cut(name, "/"); qualified {
		if !validKubeNamespace(prefix) || object == "" || strings.Contains(object, "/") || (ns != "" && ns != prefix) {
			return kube.Row{}, false
		}
		ns, name = prefix, object
	}
	if resource != "workloads" && ns != "" {
		return kube.Row{Resource: resource, Namespace: ns, Name: name}, true
	}
	// The namespace or workload kind is unspecified. Never pick the first
	// of several matching rows.
	var match kube.Row
	for _, row := range k.page.Rows {
		if row.Name == name && (ns == "" || ns == row.Namespace) {
			if match.Resource != "" {
				return kube.Row{}, false
			}
			match = row
		}
	}
	return match, match.Resource != "" && match.Namespace != ""
}

func (k *kubeWorkspace) namespaceNames() []string {
	names := slices.Concat(k.nsPicker.discovered, k.nsPicker.manual, []string{k.profile.DefaultNamespace, k.namespace.value()})
	slices.Sort(names)
	return slices.Compact(slices.DeleteFunc(names, func(s string) bool { return s == "" }))
}

func validKubeNamespace(s string) bool { return len(validation.IsDNS1123Label(s)) == 0 }

func (s *State) declareKubeNamespaces(c ui.C, k *kubeWorkspace) {
	m, p := s.messages.Kubernetes, &k.nsPicker
	const all = "*"
	p.choice = k.listNamespace()
	if k.allNamespaces {
		p.choice = all
	}
	names := append([]string{all}, k.namespaceNames()...)
	box := ui.Combobox(c, &p.choice, names, func(name string) string {
		if name == all {
			return m.AllNamespaces
		}
		return name
	}, m.Namespace).Creatable(m.UseNamespace).Grow(1)
	list := box.ComboState().ListPtr()
	if list.ValidateCreate == nil {
		list.SetValidateCreate(validKubeNamespace)
	}
	if list.Open && !p.open && p.job.done == nil {
		profile, store := k.profile, s.secrets.vault
		startKubeJob(&p.job, s.options.Invalidate, func(ctx context.Context) ([]string, error) {
			client, err := profile.connect(store)
			if err != nil {
				return nil, err
			}
			return client.Namespaces(ctx)
		}, func(names []string) { p.discovered = names })
	}
	p.open = list.Open
	value, created := box.Created()
	if !created && !box.Changed() {
		return
	}
	if created {
		if !validKubeNamespace(value) {
			return
		}
		p.manual = append(p.manual, value)
	} else {
		value = p.choice
	}
	k.allNamespaces = value == all
	if !k.allNamespaces {
		k.namespace.SetText(value)
	}
	k.clearList()
	s.readKubeResource(false, false)
	s.save()
}
