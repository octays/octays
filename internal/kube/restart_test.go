package kube

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	core "k8s.io/api/core/v1"
	policy "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
)

func managedPod() *core.Pod {
	controller := true
	return &core.Pod{ObjectMeta: metav1.ObjectMeta{
		Name: "web-0", Namespace: "team", UID: "pod-id", ResourceVersion: "17",
		OwnerReferences: []metav1.OwnerReference{{Kind: "StatefulSet", APIVersion: "apps/v1", UID: "owner", Controller: &controller}},
	}}
}

func TestKubeRestartLimitedToLiveReplicaManagedPods(t *testing.T) {
	for name, change := range map[string]func(*core.Pod){
		"bare":           func(p *core.Pod) { p.OwnerReferences = nil },
		"non-controller": func(p *core.Pod) { p.OwnerReferences[0].Controller = nil },
		"job": func(p *core.Pod) {
			p.OwnerReferences[0].Kind = "Job"
			p.OwnerReferences[0].APIVersion = "batch/v1"
		},
		"custom owner":     func(p *core.Pod) { p.OwnerReferences[0].APIVersion = "custom.io/v1" },
		"terminating":      func(p *core.Pod) { p.DeletionTimestamp = &metav1.Time{} },
		"completed":        func(p *core.Pod) { p.Status.Phase = core.PodSucceeded },
		"failed":           func(p *core.Pod) { p.Status.Phase = core.PodFailed },
		"missing identity": func(p *core.Pod) { p.UID = "" },
		"missing version":  func(p *core.Pod) { p.ResourceVersion = "" },
	} {
		t.Run(name, func(t *testing.T) {
			pod := managedPod()
			change(pod)
			row, err := resourceRow(pod)
			if err != nil {
				t.Fatal(err)
			}
			row.Resource = "pods"
			if row.CanRestartPod() || (&Client{}).RestartPod(context.Background(), row) == nil {
				t.Fatal("accepted ineligible Pod")
			}
		})
	}
}

func TestKubeRestartEvictsOnlyTheDisplayedPodVersion(t *testing.T) {
	cases := []struct {
		code      int
		reason    metav1.StatusReason
		wantError func(error) bool
	}{
		{http.StatusCreated, "", func(err error) bool { return err == nil }},
		{http.StatusForbidden, metav1.StatusReasonForbidden, apierrors.IsForbidden},
		{http.StatusConflict, metav1.StatusReasonConflict, apierrors.IsConflict},
		{http.StatusTooManyRequests, metav1.StatusReasonTooManyRequests, apierrors.IsTooManyRequests},
	}
	for _, tc := range cases {
		code := tc.code
		t.Run(http.StatusText(code), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/namespaces/team/pods/web-0/eviction" {
					t.Errorf("unexpected call %s %s", r.Method, r.URL)
				}
				var ev policy.Eviction
				if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
					t.Error(err)
					return
				}
				if ev.APIVersion != "policy/v1" || ev.Kind != "Eviction" || ev.Namespace != "team" || ev.Name != "web-0" || ev.DeleteOptions == nil || ev.DeleteOptions.Preconditions == nil {
					t.Errorf("unexpected eviction: %+v", ev)
					return
				}
				p := ev.DeleteOptions.Preconditions
				if p.UID == nil || *p.UID != "pod-id" || p.ResourceVersion == nil || *p.ResourceVersion != "17" || ev.DeleteOptions.GracePeriodSeconds != nil {
					t.Errorf("incorrect delete options: %+v", ev.DeleteOptions)
				}
				w.Header().Set("Content-Type", "application/json")
				if code == 429 {
					w.Header().Set("Retry-After", "1")
				}
				w.WriteHeader(code)
				status := metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Code: int32(code), Status: metav1.StatusSuccess}
				if code >= 400 {
					status.Status = metav1.StatusFailure
					status.Reason = tc.reason
				}
				_ = json.NewEncoder(w).Encode(status)
			}))
			defer server.Close()
			client, err := newClient(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			row, err := resourceRow(managedPod())
			if err != nil {
				t.Fatal(err)
			}
			row.Resource = "pods"
			err = client.RestartPod(context.Background(), row)
			if requests.Load() != 1 || !tc.wantError(err) {
				t.Fatalf("calls %d, error %v", requests.Load(), err)
			}
		})
	}
}
