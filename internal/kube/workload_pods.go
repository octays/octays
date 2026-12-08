package kube

import (
	"context"
	"errors"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

func (row *Row) setOwnership(obj metav1.Object) {
	row.UID = string(obj.GetUID())
	if owner := metav1.GetControllerOfNoCopy(obj); owner != nil {
		row.ControllerUID = string(owner.UID)
	}
}

func (row Row) CanExpandPods() bool {
	if row.UID == "" || row.Namespace == "" {
		return false
	}
	switch row.Resource {
	case "deployments", "statefulsets", "daemonsets", "replicasets", "replicationcontrollers", "jobs", "cronjobs":
		return true
	}
	return false
}

// WorkloadPods follows controller UIDs in the workload's namespace. Deployments
// and CronJobs own intermediate controllers, including those from older rollouts.
func (c *Client) WorkloadPods(ctx context.Context, root Row) ([]Row, error) {
	if !root.CanExpandPods() || len(validation.IsDNS1123Label(root.Namespace)) != 0 {
		return nil, errors.New("invalid workload")
	}
	owners := map[string]bool{root.UID: true}
	visit := func(resource string, consume func(Row)) error {
		for cursor := ""; ; {
			page, err := c.Read(ctx, root.Namespace, resource, "", cursor)
			if err != nil {
				return err
			}
			for _, row := range page.Rows {
				if row.Namespace == root.Namespace && owners[row.ControllerUID] {
					consume(row)
				}
			}
			cursor = page.Next
			if cursor == "" {
				return nil
			}
		}
	}
	var intermediate string
	switch root.Resource {
	case "deployments":
		intermediate = "replicasets"
	case "cronjobs":
		intermediate = "jobs"
	}
	if intermediate != "" {
		children := map[string]bool{}
		if err := visit(intermediate, func(row Row) {
			if row.UID != "" {
				children[row.UID] = true
			}
		}); err != nil {
			return nil, err
		}
		owners = children
		if len(owners) == 0 {
			return nil, nil
		}
	}
	var pods []Row
	err := visit("pods", func(row Row) { pods = append(pods, row) })
	if err != nil {
		return nil, err
	}
	slices.SortFunc(pods, func(a, b Row) int { return strings.Compare(a.Name, b.Name) })
	return pods, nil
}
