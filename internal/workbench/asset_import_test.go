package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

func TestAssetImportsThroughChooser(t *testing.T) {
	for _, tc := range []struct {
		label string
		id    gfx.ID
		data  string
	}{
		{"HexHub", hitImportHexHub, `{"data":[{"name":"server","type":2,"dirPath":"/Lab/","data":{"host":"vm.example","port":2222,"user":"ops"}}]}`},
		{"OpsKat", hitImportOpsKat, `{"version":"1.0","groups":[{"ID":1,"Name":"Lab"}],"assets":[{"Type":"ssh","GroupID":1,"Name":"server","Config":"{\"host\":\"vm.example\",\"port\":2222,\"username\":\"ops\"}"}]}`},
		{"NyaTerm", hitImportNyaTerm, `{"version":1,"sessions":[{"type":"ssh","name":"server","group_path":["Lab"],"host":"vm.example","port":2222,"username":"ops","auth":{"mode":"password","password":"example"}}]}`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "export.json")
			if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
			options := freshOptions(t)
			options.Keystore = &memKeys{}
			options.OpenFiles = func(request app.OpenFileOptions) ([]string, error) {
				if !strings.Contains(request.Title, tc.label) {
					t.Fatalf("picker title %q", request.Title)
				}
				return []string{path}, nil
			}
			state := newTestState(t, options)
			state.Click(hitImportSessions)
			if _, texts := paintedTexts(state); !contains(texts, tc.label) {
				t.Fatalf("%s missing from chooser", tc.label)
			}
			state.Click(tc.id)
			if tc.id == hitImportNyaTerm {
				if state.modal != modalSessionImportPreview || state.sessionImport.eligible != 1 {
					t.Fatal("expected password preview")
				}
				state.Click(hitImportConnectionsOnly)
			}
			if len(state.hosts) != 1 || state.modal != modalHostImportResult {
				t.Fatal("connection not imported")
			}
			host := state.hosts[0]
			if host.Address != "vm.example" || host.Label != "server" || host.Group != "Lab" || host.Port != 2222 || host.User != "ops" {
				t.Fatalf("host = %+v", host)
			}
		})
	}
}
