package kube

import (
	"context"
	"errors"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// CRDs declare the REST resource and its scope. Prefer their served storage
// version and fall back to another served version during a migration.
func instanceResource(obj *unstructured.Unstructured) *Resource {
	str := func(path ...string) string { v, _, _ := unstructured.NestedString(obj.Object, path...); return v }
	group, plural, kind, scope := str("spec", "group"), str("spec", "names", "plural"), str("spec", "names", "kind"), str("spec", "scope")
	versions, _, _ := unstructured.NestedSlice(obj.Object, "spec", "versions")
	var version string
	for _, item := range versions {
		v, _ := item.(map[string]any)
		name, _ := v["name"].(string)
		if v["served"] == true && name != "" {
			if version == "" || v["storage"] == true {
				version = name
			}
			if v["storage"] == true {
				break
			}
		}
	}
	if group == "" || plural == "" || kind == "" || version == "" || (scope != "Cluster" && scope != "Namespaced") {
		return nil
	}
	return &Resource{Name: plural, Kind: kind, Group: group, Version: version, Cluster: scope == "Cluster"}
}

func eventRow(namespace, name, uid, detail string, ref core.ObjectReference) Row {
	row := Row{Namespace: namespace, Name: name, UID: uid, Detail: detail}
	gv, err := schema.ParseGroupVersion(ref.APIVersion)
	if err != nil || ref.Name == "" || ref.Kind == "" {
		return row
	}
	row.Related = &Row{Name: ref.Name, Namespace: ref.Namespace, UID: string(ref.UID), Kind: ref.Kind, ReferenceVersion: ref.APIVersion}
	for _, r := range kinds {
		if r.Kind == ref.Kind && r.Group == gv.Group && (r.Cluster || ref.Namespace != "") {
			row.Related.Resource = r.Name
			break
		}
	}
	if row.Related.Resource == "" && (!validGroupVersion(gv) || ref.APIVersion == "") {
		row.Related = nil
	}
	return row
}

func (r Row) Expandable() bool {
	return r.KindGroup != "" || r.CanExpandPods() || r.Resource == "nodes" || r.Resource == "namespaces" || r.Instances != nil || r.Related != nil
}

func (c *Client) ReadCustom(ctx context.Context, r Resource, ns, name, cursor string) (Page, error) {
	page, err := c.readDynamic(ctx, ns, r, name, cursor)
	for i := range page.Rows {
		page.Rows[i].Custom = &r
		page.Rows[i].Resource = r.Name + "." + r.Group
	}
	return page, err
}

func (c *Client) Children(ctx context.Context, row Row, previous Page, known []string) (Page, error) {
	switch {
	case row.KindGroup != "":
		return c.Read(ctx, row.Namespace, row.KindGroup, "", previous.Next)
	case row.Resource == "namespaces":
		var page Page
		for _, group := range Catalog {
			for _, r := range group {
				if !r.Cluster {
					page.Rows = append(page.Rows, Row{Name: Label(r.Name), KindGroup: r.Name, Namespace: row.Name})
				}
			}
		}
		return page, nil
	case row.Resource == "nodes" || row.Instances != nil:
		list := func(ns, cursor string) (Page, error) {
			if row.Instances != nil {
				return c.ReadCustom(ctx, *row.Instances, ns, "", cursor)
			}
			selector := fields.OneTermEqualSelector("spec.nodeName", row.Name).String()
			return readFiltered(ctx, c.api, ns, "pods", "", cursor, selector)
		}
		if row.Instances != nil && row.Instances.Cluster {
			return list("", previous.Next)
		}
		return c.listAcross(previous, list, func() ([]string, error) { return c.visibleNamespaces(ctx, known) })
	case row.Related != nil:
		ref := row.Related
		var page Page
		var err error
		if ref.Resource != "" {
			page, err = c.Read(ctx, ref.Namespace, ref.Resource, ref.Name, "")
		} else {
			gv, _ := schema.ParseGroupVersion(ref.ReferenceVersion)
			var r Resource
			r, err = c.resolveKind(ctx, gv.WithKind(ref.Kind))
			if err != nil {
				return Page{}, err
			}
			if !r.Cluster && ref.Namespace == "" {
				return Page{}, errors.New("event reference has no namespace")
			}
			page, err = c.ReadCustom(ctx, r, ref.Namespace, ref.Name, "")
		}
		if err == nil && len(page.Rows) > 0 && ref.UID != "" && page.Rows[0].UID != ref.UID {
			page.Rows = nil
		}
		return page, err
	case row.CanExpandPods():
		rows, err := c.WorkloadPods(ctx, row)
		return Page{Rows: rows}, err
	}
	return Page{}, errors.New("resource has no children")
}
