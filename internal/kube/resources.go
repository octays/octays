package kube

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

type Resource struct {
	Name, Kind, Group, Version string
	Cluster                    bool
}

var workloadControllers = []Resource{
	{"deployments", "Deployment", "apps", "v1", false},
	{"statefulsets", "StatefulSet", "apps", "v1", false}, {"daemonsets", "DaemonSet", "apps", "v1", false},
	{"replicasets", "ReplicaSet", "apps", "v1", false}, {"jobs", "Job", "batch", "v1", false},
	{"cronjobs", "CronJob", "batch", "v1", false}, {"replicationcontrollers", "ReplicationController", "", "v1", false},
}

// The catalog also bounds the API paths the desktop resource browser can request.
var Catalog = [][]Resource{
	slices.Concat([]Resource{{"pods", "Pod", "", "v1", false}}, workloadControllers),
	{
		{"services", "Service", "", "v1", false}, {"ingresses", "Ingress", "networking.k8s.io", "v1", false},
		{"networkpolicies", "NetworkPolicy", "networking.k8s.io", "v1", false}, {"endpointslices", "EndpointSlice", "discovery.k8s.io", "v1", false},
		{"ingressclasses", "IngressClass", "networking.k8s.io", "v1", true},
	},
	{
		{"configmaps", "ConfigMap", "", "v1", false}, {"secrets", "Secret", "", "v1", false}, {"serviceaccounts", "ServiceAccount", "", "v1", false},
		{"horizontalpodautoscalers", "HorizontalPodAutoscaler", "autoscaling", "v2", false}, {"poddisruptionbudgets", "PodDisruptionBudget", "policy", "v1", false},
		{"resourcequotas", "ResourceQuota", "", "v1", false}, {"limitranges", "LimitRange", "", "v1", false},
	},
	{
		{"persistentvolumeclaims", "PersistentVolumeClaim", "", "v1", false}, {"persistentvolumes", "PersistentVolume", "", "v1", true},
		{"storageclasses", "StorageClass", "storage.k8s.io", "v1", true},
	},
	{
		{"roles", "Role", "rbac.authorization.k8s.io", "v1", false}, {"rolebindings", "RoleBinding", "rbac.authorization.k8s.io", "v1", false},
		{"clusterroles", "ClusterRole", "rbac.authorization.k8s.io", "v1", true}, {"clusterrolebindings", "ClusterRoleBinding", "rbac.authorization.k8s.io", "v1", true},
	},
	{
		{"events", "Event", "", "v1", false}, {"nodes", "Node", "", "v1", true}, {"namespaces", "Namespace", "", "v1", true},
		{"customresourcedefinitions", "CustomResourceDefinition", "apiextensions.k8s.io", "v1", true},
	},
}

var kinds = func() map[string]Resource {
	m := make(map[string]Resource)
	for _, group := range Catalog {
		for _, r := range group {
			m[r.Name] = r
		}
	}
	return m
}()

func ClusterScoped(resource string) bool { return kinds[resource].Cluster }

func (c *Client) readDynamic(ctx context.Context, ns string, r Resource, name, cursor string) (Page, error) {
	base := c.dynamic.Resource(schema.GroupVersionResource{Group: r.Group, Version: r.Version, Resource: r.Name})
	var client dynamic.ResourceInterface = base
	if !r.Cluster {
		client = base.Namespace(ns)
	}
	row := func(obj *unstructured.Unstructured) Row {
		detail := resourceDetail(r.Kind, obj)
		item := Row{Namespace: obj.GetNamespace(), Name: obj.GetName(), Kind: r.Kind, Resource: r.Name, Detail: detail}
		item.setOwnership(obj)
		if r.Name == "customresourcedefinitions" && r.Group == "apiextensions.k8s.io" {
			item.Instances = instanceResource(obj)
		}
		return item
	}
	if name != "" {
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return Page{}, errors.New("invalid resource name")
		}
		obj, err := client.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return Page{}, err
		}
		return Page{Rows: []Row{row(obj)}}, nil
	}
	list, err := client.List(ctx, metav1.ListOptions{Limit: 100, Continue: cursor})
	if err != nil {
		return Page{}, err
	}
	page := Page{Next: list.GetContinue()}
	for i := range list.Items {
		page.Rows = append(page.Rows, row(&list.Items[i]))
	}
	return page, nil
}

// Show the identifying fields used to distinguish objects of each kind. Keep
// Secret values and ConfigMap contents out of the browser.
var summaryFields = map[string][]string{
	"StatefulSet": {"status.readyReplicas", "spec.replicas", "spec.serviceName"}, "ReplicaSet": {"status.readyReplicas", "spec.replicas"},
	"DaemonSet": {"status.numberReady", "status.desiredNumberScheduled"}, "ReplicationController": {"status.readyReplicas", "spec.replicas"},
	"Job": {"status.active", "status.succeeded", "status.failed", "spec.completions"}, "CronJob": {"spec.schedule", "spec.suspend", "status.lastScheduleTime"},
	"Ingress": {"spec.ingressClassName", "spec.rules[].host"}, "IngressClass": {"spec.controller"}, "NetworkPolicy": {"spec.policyTypes"},
	"EndpointSlice": {"addressType"}, "Secret": {"type"}, "PersistentVolume": {"status.phase", "spec.capacity.storage", "spec.storageClassName"},
	"PersistentVolumeClaim": {"status.phase", "status.capacity.storage", "spec.storageClassName"}, "StorageClass": {"provisioner", "reclaimPolicy"},
	"RoleBinding": {"roleRef.kind", "roleRef.name", "subjects[].name"}, "ClusterRoleBinding": {"roleRef.kind", "roleRef.name", "subjects[].name"},
	"Node": {"status.nodeInfo.kubeletVersion", "status.nodeInfo.operatingSystem"}, "Namespace": {"status.phase"},
	"CustomResourceDefinition": {"spec.group", "spec.names.kind", "spec.scope"}, "HorizontalPodAutoscaler": {"spec.scaleTargetRef.name", "status.currentReplicas", "spec.maxReplicas"},
	"PodDisruptionBudget": {"status.currentHealthy", "status.disruptionsAllowed"}, "ResourceQuota": {"spec.hard"}, "ServiceAccount": {"imagePullSecrets[].name"},
}

func resourceDetail(kind string, obj *unstructured.Unstructured) string {
	parts := []string{kind}
	for _, path := range summaryFields[kind] {
		before, item, isList := strings.Cut(path, "[].")
		keys := strings.Split(before, ".")
		value, found, _ := unstructured.NestedFieldNoCopy(obj.Object, keys...)
		if !found {
			continue
		}
		if isList {
			var names []string
			items, _ := value.([]any)
			for _, v := range items {
				entry, _ := v.(map[string]any)
				if name, ok := entry[item].(string); ok {
					names = append(names, name)
				}
			}
			value = strings.Join(names, ", ")
		}
		parts = append(parts, keys[len(keys)-1]+"="+fmt.Sprint(value))
	}
	if key := map[string]string{"Role": "rules", "ClusterRole": "rules", "LimitRange": "spec.limits", "ConfigMap": "data"}[kind]; key != "" {
		value, _, _ := unstructured.NestedFieldNoCopy(obj.Object, strings.Split(key, ".")...)
		switch v := value.(type) {
		case []any:
			parts = append(parts, fmt.Sprintf("%s=%d", key, len(v)))
		case map[string]any:
			keys := make([]string, 0, len(v))
			for name := range v {
				keys = append(keys, name)
			}
			slices.Sort(keys)
			parts = append(parts, strings.Join(keys, ", "))
		}
	}
	return strings.Join(parts, "  ·  ")
}

type WorkloadCursor struct {
	Index int
	Page  *Page
}

// Workloads reads each kind independently because namespace roles often grant
// different permissions to each controller kind. Pods are read on expansion.
func (c *Client) Workloads(ctx context.Context, ns string, previous Page, known []string) (Page, error) {
	namespaces := sync.OnceValues(func() ([]string, error) { return c.visibleNamespaces(ctx, known) })
	var result Page
	var cursor WorkloadCursor
	if previous.Workload != nil {
		cursor = *previous.Workload
	}
	for cursor.Index < len(workloadControllers) {
		r := workloadControllers[cursor.Index]
		var prev Page
		if cursor.Page != nil {
			prev = *cursor.Page
		}
		var part Page
		var err error
		if ns == "" {
			part, err = c.readAcross(ctx, r.Name, prev, namespaces)
		} else {
			part, err = c.Read(ctx, ns, r.Name, "", prev.Next)
		}
		if err != nil && !apierrors.IsForbidden(err) && !apierrors.IsNotFound(err) {
			return Page{}, err
		}
		result.Partial = result.Partial || err != nil || part.Scoped != nil
		for _, item := range part.Rows {
			item.Resource, item.Kind = r.Name, r.Kind
			result.Rows = append(result.Rows, item)
		}
		if part.HasNext() {
			part.Rows = nil
			cursor.Page = &part
			result.Workload = &cursor
			break
		}
		cursor.Page = nil
		cursor.Index++
		if len(result.Rows) >= 100 && cursor.Index < len(workloadControllers) {
			result.Workload = &cursor
			break
		}
	}
	return result, nil
}

func Label(resource string) string {
	r := kinds[resource]
	if r.Kind == "" {
		return resource
	}
	if strings.HasSuffix(r.Kind, "Policy") {
		return strings.TrimSuffix(r.Kind, "y") + "ies"
	}
	if strings.HasSuffix(r.Kind, "Class") || r.Kind == "Ingress" {
		return r.Kind + "es"
	}
	return r.Kind + "s"
}
