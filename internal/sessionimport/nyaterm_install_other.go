//go:build !windows

package sessionimport

import (
	"os"
	"path/filepath"
	"runtime"
)

// InstalledNyaTerm finds the packaged application. The backup cannot choose
// which executable receives the master password.
func InstalledNyaTerm() string {
	var paths []string
	switch runtime.GOOS {
	case "darwin":
		const bundle = "NyaTerm.app/Contents/MacOS/NyaTerm"
		paths = append(paths, filepath.Join("/Applications", bundle))
		if home, err := os.UserHomeDir(); err == nil {
			paths = append(paths, filepath.Join(home, "Applications", bundle))
		}
	case "linux":
		paths = []string{"/opt/nyaterm/nyaterm", "/usr/bin/nyaterm", "/usr/local/bin/nyaterm"}
	}
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}
