package workbench

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
)

func TestXftpPartialImportNamesWarnings(t *testing.T) {
	dir := t.TempDir()
	var paths []string
	for _, file := range []struct{ name, settings string }{
		{"1-good.xfp", "Host=files.example.test\nProtocol=SFTP"},
		{"2-bad-%s.xfp", "Protocol=SFTP"},
		{"3-port.xfp", "Host=files.example.test\nPort=65536"},
	} {
		path := filepath.Join(dir, file.name)
		if err := os.WriteFile(path, []byte("[Connection]\n"+file.settings+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	options := freshOptions(t)
	options.OpenFiles = func(app.OpenFileOptions) ([]string, error) { return paths, nil }
	state := newTestState(t, options)
	state.Click(hitImportSessions)
	state.Click(hitImportXftp)
	m := state.messages.Tools
	warnings := state.hostImportResult.warnings
	if state.modal != modalHostImportResult || len(state.hosts) != 1 || len(warnings) < 2 ||
		warnings[0] != fmt.Sprintf(m.ImportXftpMissingHostFmt, "2-bad-%s.xfp") ||
		warnings[1] != fmt.Sprintf(m.ImportXftpInvalidPortFmt, "3-port.xfp") {
		t.Fatalf("modal %d, hosts %d, unexpected import warnings: %q", state.modal, len(state.hosts), warnings)
	}
	// The result shows under the chooser's title, not the category it was
	// opened from.
	if state.hostImportResult.title != m.ImportChooserTitle {
		t.Errorf("title = %q, want %q", state.hostImportResult.title, m.ImportChooserTitle)
	}
}

func TestXftpImportKeepsSSHHostsAndSkipsDuplicates(t *testing.T) {
	dir := t.TempDir()
	for name, protocol := range map[string]string{"downloads.xfp": "FTP", "uploads.xfp": "SFTP"} {
		data := "[Connection]\nHost=files.example.test\nUserName=tester\nPassword=ignored\nProtocol=" + protocol + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	options := freshOptions(t)
	options.OpenFiles = func(app.OpenFileOptions) ([]string, error) {
		return []string{filepath.Join(dir, "downloads.xfp"), filepath.Join(dir, "uploads.xfp")}, nil
	}
	state := newTestState(t, options)
	before := len(state.hosts)
	state.Click(hitImportSessions)
	state.Click(hitImportXftp)
	// Octays has no FTP sessions: the FTP profile is skipped, the SFTP one
	// becomes an SSH host.
	if state.modal != modalHostImportResult || len(state.hosts) != before+1 {
		t.Fatalf("import: modal %v, hosts %d", state.modal, len(state.hosts)-before)
	}
	host := state.hosts[before]
	if host.Label != "uploads" || host.Address != "files.example.test" || !host.isSSH() || host.Port != defaultPort || host.User != "tester" {
		t.Errorf("SFTP host: %+v", host)
	}
	state.Click(hitHostImportClose)
	state.Click(hitImportSessions)
	state.Click(hitImportXftp)
	if state.modal != modalHostImportResult || len(state.hosts) != before+1 {
		t.Fatal("re-importing the same files should skip the host")
	}
}
