package workbench

import (
	"strconv"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"octays/internal/kube"
)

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
