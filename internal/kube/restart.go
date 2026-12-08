package kube

import (
	"context"
	"encoding/json"
	"errors"

	core "k8s.io/api/core/v1"
	policy "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Only offer replacement for live Pods managed by replica-maintaining controllers.
// A Job may count eviction as a failed attempt, and a bare Pod has no replacement.
func podRestartVersion(p *core.Pod) string {
	if p.DeletionTimestamp != nil || p.Status.Phase == core.PodFailed || p.Status.Phase == core.PodSucceeded {
		return ""
	}
	owner := metav1.GetControllerOfNoCopy(p)
	if owner == nil || owner.UID == "" {
		return ""
	}
	switch owner.APIVersion + "/" + owner.Kind {
	case "apps/v1/ReplicaSet", "apps/v1/StatefulSet", "apps/v1/DaemonSet", "v1/ReplicationController":
		return p.ResourceVersion
	}
	return ""
}

func (row Row) CanRestartPod() bool {
	return row.Resource == "pods" && row.Pod != nil && row.Pod.restartVersion != "" && row.UID != "" &&
		len(validation.IsDNS1123Label(row.Namespace)) == 0 && len(validation.IsDNS1123Subdomain(row.Name)) == 0
}

func (c *Client) RestartPod(ctx context.Context, row Row) error {
	if !row.CanRestartPod() {
		return errors.New("invalid Kubernetes Pod restart target")
	}
	uid := types.UID(row.UID)
	body, err := json.Marshal(policy.Eviction{
		TypeMeta:   metav1.TypeMeta{APIVersion: "policy/v1", Kind: "Eviction"},
		ObjectMeta: metav1.ObjectMeta{Name: row.Name, Namespace: row.Namespace},
		DeleteOptions: &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{
			UID: &uid, ResourceVersion: &row.Pod.restartVersion,
		}},
	})
	if err != nil {
		return err
	}
	return c.api.Post().Namespace(row.Namespace).Resource("pods").Name(row.Name).SubResource("eviction").
		SetHeader("Content-Type", "application/json").Body(body).MaxRetries(0).Do(ctx).Error()
}
