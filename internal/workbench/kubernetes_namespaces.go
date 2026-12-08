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
