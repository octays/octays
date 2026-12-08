package kube

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"k8s.io/apimachinery/pkg/util/validation"
	"net/url"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Namespaces reads only names, following the server's continuation tokens.
func (c *Client) Namespaces(ctx context.Context) ([]string, error) {
	var names []string
	for cursor := ""; ; {
		page, err := c.Read(ctx, "", "namespaces", "", cursor)
		if err != nil {
			return nil, err
		}
		for _, row := range page.Rows {
			names = append(names, row.Name)
		}
		cursor = page.Next
		if cursor == "" {
			slices.Sort(names)
			return slices.Compact(names), nil
		}
	}
}

// Rancher routes a downstream cluster's Kubernetes and Steve APIs under the same prefix.
func rancherDownstream(server string) bool {
	u, err := url.Parse(server)
	if err != nil {
		return false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	n := len(parts)
	return n >= 3 && parts[n-3] == "k8s" && parts[n-2] == "clusters" && parts[n-1] != ""
}

func (c *Client) namespacePage(ctx context.Context, cursor string) (Page, error) {
	const prefix = "rancher:"
	token, fromRancher := strings.CutPrefix(cursor, prefix)
	var forbidden error
	if !fromRancher {
		page, err := c.readDynamic(ctx, "", kinds["namespaces"], "", cursor)
		if !apierrors.IsForbidden(err) || cursor != "" || !rancherDownstream(c.streamConfig.Host) {
			return page, err
		}
		forbidden = err
	}
	req := c.api.Get().AbsPath("/v1/namespaces").Param("limit", "500").SetHeader("Accept", "application/json")
	if token != "" {
		req.Param("continue", token)
	}
	data, err := req.DoRaw(ctx)
	if err != nil {
		if forbidden != nil && (apierrors.IsNotFound(err) || apierrors.IsForbidden(err)) {
			return Page{}, forbidden
		}
		return Page{}, err
	}
	var collection struct {
		Data []struct {
			ID       string
			Metadata struct{ Name, UID string }
			Status   struct{ Phase string }
		}
		Continue string
	}
	if err := json.Unmarshal(data, &collection); err != nil {
		return Page{}, err
	}
	if collection.Data == nil {
		return Page{}, fmt.Errorf("invalid Rancher namespace collection")
	}
	page := Page{}
	for _, ns := range collection.Data {
		name := cmp.Or(ns.Metadata.Name, ns.ID)
		if len(validation.IsDNS1123Label(name)) == 0 {
			page.Rows = append(page.Rows, Row{Resource: "namespaces", Kind: "Namespace", Name: name, UID: ns.Metadata.UID, Detail: ns.Status.Phase})
		}
	}
	if collection.Continue != "" {
		if collection.Continue == token {
			return Page{}, fmt.Errorf("repeated Rancher namespace continuation")
		}
		page.Next = prefix + collection.Continue
	}
	return page, nil
}

// NamespaceCursor retains the namespace snapshot for a paged, RBAC-limited list.
// Next is the Kubernetes continuation for the first remaining namespace.
type NamespaceCursor struct {
	readable  bool
	denied    error
	Remaining []string
	Next      string
}

func (p Page) HasNext() bool {
	return p.Workload != nil || p.Next != "" || (p.Scoped != nil && len(p.Scoped.Remaining) > 0)
}

func (c *Client) ReadAll(ctx context.Context, resource string, previous Page, known []string) (Page, error) {
	return c.readAcross(ctx, resource, previous, func() ([]string, error) { return c.visibleNamespaces(ctx, known) })
}

func (c *Client) visibleNamespaces(ctx context.Context, known []string) ([]string, error) {
	names, err := c.Namespaces(ctx)
	if err != nil && !apierrors.IsForbidden(err) {
		return nil, err
	}
	names = append(names, known...)
	slices.Sort(names)
	return slices.Compact(names), nil
}

func (c *Client) readAcross(ctx context.Context, resource string, previous Page, namespaces func() ([]string, error)) (Page, error) {
	return c.listAcross(previous, func(ns, cursor string) (Page, error) { return c.Read(ctx, ns, resource, "", cursor) }, namespaces)
}

func (c *Client) listAcross(previous Page, list func(ns, cursor string) (Page, error), namespaces func() ([]string, error)) (Page, error) {
	scope := previous.Scoped
	if scope == nil {
		page, err := list("", previous.Next)
		if previous.Next != "" || !apierrors.IsForbidden(err) {
			return page, err
		}
		names, discoverErr := namespaces()
		if discoverErr != nil {
			return Page{}, discoverErr
		}
		scope = &NamespaceCursor{Remaining: names, denied: err}
	}

	// Bound work per click even for large clusters with many denied namespaces.
	next := *scope
	page := Page{Scoped: &next}
	for reads := 0; len(next.Remaining) > 0 && reads < 12; reads++ {
		part, err := list(next.Remaining[0], next.Next)
		if err != nil && !apierrors.IsForbidden(err) && !apierrors.IsNotFound(err) {
			return Page{}, err
		}
		if err == nil {
			next.readable = true
		}
		page.Rows = append(page.Rows, part.Rows...)
		next.Next = part.Next
		if next.Next == "" {
			next.Remaining = next.Remaining[1:]
		}
		if len(page.Rows) >= 100 {
			break
		}
	}
	if !next.readable && len(next.Remaining) == 0 && next.denied != nil {
		return Page{}, next.denied
	}
	return page, nil
}
