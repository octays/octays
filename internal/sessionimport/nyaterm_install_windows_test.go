package sessionimport

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindWindowsNyaTermUsesInstallerLocation(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "LOCALAPPDATA"} {
		t.Setenv(name, root)
	}
	registered := filepath.Join(root, "custom install")
	programs := filepath.Join(root, "Programs", "NyaTerm")
	for _, dir := range []string{registered, programs} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "NyaTerm.exe"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	readDir := func(key string) string {
		if key == `Software\NyaTerm` {
			return registered
		}
		return ""
	}
	if got := findWindowsNyaTerm(readDir); got != filepath.Join(registered, "NyaTerm.exe") {
		t.Fatalf("registered install: got %q", got)
	}
	if err := os.Remove(filepath.Join(registered, "NyaTerm.exe")); err != nil {
		t.Fatal(err)
	}
	if got := findWindowsNyaTerm(readDir); got != filepath.Join(programs, "NyaTerm.exe") {
		t.Fatalf("stale registry entry: got %q", got)
	}
}
