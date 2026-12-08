package workbench

import (
	"fmt"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"octays/internal/kube"
)

func TestKubernetesManifestWheel(t *testing.T) {
	var content strings.Builder
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&content, "manifest-line-%03d: value\n", i)
	}
	for _, phase := range []string{"edit", "preview"} {
		t.Run(phase, func(t *testing.T) {
			s := newTestState(t, testOptions(t))
			s.activeSection = sectionKubernetes
			k := &kubeWorkspace{profile: savedKubeProfile{Context: "fixture"}, resource: "configmaps"}
			s.kubernetes.active = k
			s.kubernetes.clusters = []*kubeWorkspace{k}
			s.openKubeEditor(k, false)
			e := s.kubernetes.editor
			field := &e.yaml
			if phase == "preview" {
				e.ready = []kube.Manifest{kube.Builtin("configmaps").NewManifest("qa")}
				field = &e.preview
			}
			field.SetText(content.String())
			field.Select(0, 0)
			v, err := headless.Open(s.WindowConfig(app.Config{Width: 1100, Height: 760, Tree: Tree(), Paint: s.Paint}), nil, headless.Options{Scale: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			check := func(first, last bool) {
				t.Helper()
				if err := v.Rest(); err != nil {
					t.Fatal(err)
				}
				if v.HasText("manifest-line-000") != first || v.HasText("manifest-line-119") != last {
					t.Fatalf("unexpected visible lines: %v", v.Texts())
				}
			}
			check(true, false)
			for _, dy := range []float32{10000, -10000} {
				if err := v.Scroll(gfx.ScrollEvent{X: 550, Y: 380, DeltaY: dy}); err != nil {
					t.Fatal(err)
				}
				check(dy < 0, dy > 0)
			}
			if field.Text() != content.String() {
				t.Fatal("scroll changed document")
			}
		})
	}
}
