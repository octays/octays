package workbench

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"octays/internal/kube"
)

func TestKubeResourceSidebarHeightAndScroll(t *testing.T) {
	s := newTestState(t, testOptions(t))
	s.activeSection = sectionKubernetes
	k := &kubeWorkspace{profile: savedKubeProfile{Context: "fixture"}, resource: "nodes", clusterNavOpen: true, started: true}
	s.kubernetes.active = k
	s.kubernetes.clusters = []*kubeWorkspace{k}
	for i := 1; i < 12; i++ {
		s.kubernetes.clusters = append(s.kubernetes.clusters, &kubeWorkspace{profile: savedKubeProfile{Context: "cluster-" + strconv.Itoa(i)}})
	}
	view, err := headless.Open(s.WindowConfig(app.Config{Width: 1100, Height: 900, Tree: Tree(), Paint: s.Paint}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	firstSection := func() gfx.Rect {
		t.Helper()
		hit, err := view.Locate(s.messages.Kubernetes.Sections[0])
		if err != nil {
			t.Fatal(err)
		}
		return hit.Bounds
	}
	large := firstSection()
	if err := view.Resize(1100, 600); err != nil {
		t.Fatal(err)
	}
	small := firstSection()
	// The top of the lower 40% moves by 60% of the window height change.
	if delta := large.Y - small.Y; math.Abs(float64(delta)-180) > 2 {
		t.Fatalf("resource section moved by %.1f pixels after a 300-pixel resize, want 180", delta)
	}
	cluster, ok := hitByIDSnapshot(view.Snapshot().Hits, hitKubeCluster.At(0))
	if !ok {
		t.Fatal("missing first cluster")
	}
	if err := view.Scroll(gfx.ScrollEvent{X: cluster.Bounds.X + 10, Y: cluster.Bounds.Y + 10, DeltaY: 1000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := hitByIDSnapshot(view.Snapshot().Hits, hitKubeCluster.At(11)); !ok || firstSection().Y != small.Y {
		t.Fatal("cluster list did not scroll independently above the pinned resource types")
	}
	last := kube.Label("customresourcedefinitions")
	if _, err := view.Locate(last); err == nil {
		t.Fatal("expected last resource type to be below the small viewport")
	}
	if err := view.Scroll(gfx.ScrollEvent{X: small.X + 10, Y: small.Y + 10, DeltaY: 1000, Precise: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := view.Locate(last); err != nil {
		t.Fatalf("last resource type is unreachable after scrolling: %v", err)
	}
}

func TestKubeTreeColumnsStayAligned(t *testing.T) {
	for _, width := range []int{900, 1350} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			state := newTestState(t, testOptions(t))
			state.activeSection = sectionKubernetes
			longName := "monitoring-" + strings.Repeat("metrics-", 16) + "controller"
			rows := []kube.Row{
				{Resource: "deployments", Name: "db", Detail: "1/2"},
				{Resource: "deployments", Name: longName, Detail: "2/3"},
			}
			child := kube.Row{Resource: "pods", Name: "db-pod", Pod: &kube.Pod{Status: "Running"}}
			k := &kubeWorkspace{profile: savedKubeProfile{Context: "fixture"}, resource: "deployments", listed: true, page: kube.Page{Rows: rows},
				branches: map[string]*kubeBranch{treeItem("", rows[0]).key: {page: kube.Page{Rows: []kube.Row{child}}}},
			}
			state.kubernetes.active = k
			state.kubernetes.clusters = []*kubeWorkspace{k}
			view, err := headless.Open(app.Config{Width: width, Height: 760, Tree: Tree(), Paint: state.Paint, OnResize: state.Resize}, nil, headless.Options{Scale: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer view.Close()
			if err := view.Rest(); err != nil {
				t.Fatal(err)
			}
			if _, err := view.Locate(longName); err != nil {
				t.Fatalf("full resource name unavailable: %v", err)
			}
			status := map[string]float32{}
			var nameEnd float32
			for _, text := range view.Snapshot().Texts {
				switch text.Value {
				case "1/2", "2/3", "Running":
					status[text.Value] = text.Bounds.X
				default:
					if strings.HasPrefix(text.Value, "monitor") && strings.HasSuffix(text.Value, "…") {
						nameEnd = text.Bounds.X + text.Bounds.Width
					}
				}
			}
			if len(status) != 3 || status["1/2"] != status["2/3"] || status["Running"] != status["1/2"] {
				t.Fatalf("status columns at %v", status)
			}
			if nameEnd <= 0 || nameEnd > status["2/3"] {
				t.Fatalf("truncated name ends at %v, status starts at %v", nameEnd, status["2/3"])
			}
		})
	}
}
