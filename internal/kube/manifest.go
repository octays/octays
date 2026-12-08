package kube

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	kjson "k8s.io/apimachinery/pkg/util/json"
	"strings"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"
)

type Manifest struct {
	Resource Resource
	Object   *unstructured.Unstructured
}

func Builtin(name string) Resource { return kinds[name] }

func (r Resource) APIVersion() string {
	return schema.GroupVersion{Group: r.Group, Version: r.Version}.String()
}

func (r Resource) NewManifest(ns string) Manifest {
	metadata := map[string]any{"name": ""}
	if !r.Cluster {
		metadata["namespace"] = ns
	}
	obj := &unstructured.Unstructured{Object: map[string]any{"metadata": metadata}}
	obj.SetAPIVersion(r.APIVersion())
	obj.SetKind(r.Kind)
	return Manifest{Resource: r, Object: obj}
}

func (m Manifest) YAML() (string, error) {
	doc := m.Object.DeepCopy()
	delete(doc.Object, "status")
	unstructured.RemoveNestedField(doc.Object, "metadata", "managedFields")
	data, err := yaml.Marshal(doc.Object)
	return string(data), err
}

func (c *Client) manifestAPI(r Resource, ns string) dynamic.ResourceInterface {
	base := c.dynamic.Resource(schema.GroupVersionResource{Group: r.Group, Version: r.Version, Resource: r.Name})
	if r.Cluster {
		return base
	}
	return base.Namespace(ns)
}

func (c *Client) FetchManifest(ctx context.Context, r Resource, ns, name, uid string) (Manifest, error) {
	if r.Name == "" || name == "" || (!r.Cluster && ns == "") {
		return Manifest{}, errors.New("invalid edit target")
	}
	obj, err := c.manifestAPI(r, ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return Manifest{}, err
	}
	if uid != "" && string(obj.GetUID()) != uid {
		return Manifest{}, errors.New("object was replaced; select it again")
	}
	if obj.GetResourceVersion() == "" {
		return Manifest{}, errors.New("missing resourceVersion")
	}
	return Manifest{r, obj}, nil
}

func decodeDocuments(text string) ([]map[string]any, error) {
	reader := kyaml.NewYAMLReader(bufio.NewReader(strings.NewReader(text)))
	var docs []map[string]any
	for {
		data, err := reader.Read()
		if err == io.EOF {
			return docs, nil
		}
		if err != nil {
			return nil, err
		}
		raw, err := yaml.YAMLToJSONStrict(data)
		if err != nil {
			return nil, err
		}
		var fields map[string]any
		if err = kjson.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		if fields != nil {
			docs = append(docs, fields)
		}
	}
}

func ParseManifests(text string) ([]*unstructured.Unstructured, error) {
	fields, err := decodeDocuments(text)
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, errors.New("empty manifest")
	}
	docs := make([]*unstructured.Unstructured, 0, len(fields))
	for _, f := range fields {
		obj := &unstructured.Unstructured{Object: f}
		if obj.GetAPIVersion() == "" || obj.GetKind() == "" {
			return nil, errors.New("apiVersion and kind are required")
		}
		docs = append(docs, obj)
	}
	return docs, nil
}

func validGroupVersion(gv schema.GroupVersion) bool {
	return len(validation.IsDNS1035Label(gv.Version)) == 0 && (gv.Group == "" || len(validation.IsDNS1123Subdomain(gv.Group)) == 0)
}

func (c *Client) resolveKind(ctx context.Context, gvk schema.GroupVersionKind) (Resource, error) {
	for _, r := range kinds {
		if r.Kind == gvk.Kind && r.Group == gvk.Group && r.Version == gvk.Version {
			return r, nil
		}
	}
	// Ask only for this API group/version. A restricted account can still use
	// the built-in catalog without listing discovery endpoints.
	path := "/api/" + gvk.Version
	if gvk.Group != "" {
		path = "/apis/" + gvk.Group + "/" + gvk.Version
	}
	raw, err := c.api.Get().AbsPath(path).Do(ctx).Raw()
	if err != nil {
		return Resource{}, err
	}
	var list metav1.APIResourceList
	if err = json.Unmarshal(raw, &list); err != nil {
		return Resource{}, err
	}
	for _, r := range list.APIResources {
		if r.Kind == gvk.Kind && !strings.Contains(r.Name, "/") {
			return Resource{Name: r.Name, Kind: r.Kind, Group: gvk.Group, Version: gvk.Version, Cluster: !r.Namespaced}, nil
		}
	}
	return Resource{}, fmt.Errorf("unknown resource %s", gvk)
}

// Prepare all documents before the first write. Each prepared object has an
// explicit endpoint and namespace, which the editor shows before submission.
func (c *Client) PrepareManifests(ctx context.Context, text, defaultNS string, hint Resource, original *Manifest) ([]Manifest, error) {
	docs, err := ParseManifests(text)
	if err != nil {
		return nil, err
	}
	if original != nil && len(docs) != 1 {
		return nil, errors.New("editing requires one document")
	}
	var result []Manifest
	seen := map[string]bool{}
	for _, obj := range docs {
		r := hint
		gv, err := schema.ParseGroupVersion(obj.GetAPIVersion())
		if err != nil {
			return nil, err
		}
		if !validGroupVersion(gv) {
			return nil, errors.New("invalid apiVersion")
		}
		if r.Kind != obj.GetKind() || r.APIVersion() != obj.GetAPIVersion() {
			r, err = c.resolveKind(ctx, gv.WithKind(obj.GetKind()))
			if err != nil {
				return nil, err
			}
		}
		if obj.GetName() == "" {
			return nil, errors.New("metadata.name is required")
		}
		if !r.Cluster && obj.GetNamespace() == "" {
			obj.SetNamespace(defaultNS)
		}
		if !r.Cluster && len(validation.IsDNS1123Label(obj.GetNamespace())) != 0 {
			return nil, errors.New("a valid metadata.namespace is required")
		}
		if r.Cluster && obj.GetNamespace() != "" {
			return nil, fmt.Errorf("%s is cluster-scoped", r.Kind)
		}
		if original != nil {
			old := original.Object
			if r != original.Resource || obj.GetNamespace() != old.GetNamespace() || obj.GetName() != old.GetName() || obj.GetUID() != old.GetUID() || obj.GetResourceVersion() != old.GetResourceVersion() {
				return nil, errors.New("editing must preserve kind, name, namespace, uid and resourceVersion")
			}
			obj.SetManagedFields(old.GetManagedFields())
			if status, ok := old.Object["status"]; ok {
				obj.Object["status"] = status
			}
		} else if obj.GetResourceVersion() != "" || obj.GetUID() != "" {
			return nil, errors.New("remove metadata.uid and metadata.resourceVersion before creating a new object")
		}
		if original == nil {
			delete(obj.Object, "status")
			obj.SetManagedFields(nil)
		}
		key := strings.Join([]string{r.Group, r.Name, obj.GetNamespace(), obj.GetName()}, "/")
		if seen[key] {
			return nil, fmt.Errorf("duplicate object %s", key)
		}
		seen[key] = true
		result = append(result, Manifest{r, obj})
	}
	return result, nil
}

func (c *Client) WriteManifest(ctx context.Context, m Manifest, original *Manifest) error {
	api := c.manifestAPI(m.Resource, m.Object.GetNamespace())
	if original != nil {
		_, err := api.Update(ctx, m.Object, metav1.UpdateOptions{FieldValidation: "Strict"})
		if !apierrors.IsForbidden(err) {
			return err
		}
		before, err := original.Object.MarshalJSON()
		if err != nil {
			return err
		}
		after, err := m.Object.MarshalJSON()
		if err != nil {
			return err
		}
		delta, err := jsonpatch.CreateMergePatch(before, after)
		if err != nil {
			return err
		}
		// The delta normally omits the unchanged resourceVersion. Keep it as
		// a precondition for accounts allowed to patch but not replace objects.
		guard, err := json.Marshal(map[string]any{"metadata": map[string]string{"resourceVersion": original.Object.GetResourceVersion()}})
		if err != nil {
			return err
		}
		delta, err = jsonpatch.MergePatch(delta, guard)
		if err != nil {
			return err
		}
		_, err = api.Patch(ctx, m.Object.GetName(), types.MergePatchType, delta, metav1.PatchOptions{FieldValidation: "Strict"})
		return err
	}
	_, err := api.Create(ctx, m.Object, metav1.CreateOptions{FieldValidation: "Strict"})
	return err
}
