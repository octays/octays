package sessionimport

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// InstalledNyaTerm checks the installer's recorded location before falling back
// to the standard per-user and machine-wide directories.
func InstalledNyaTerm() string {
	return findWindowsNyaTerm(nyaRegisteredDir)
}

func findWindowsNyaTerm(registeredDir func(string) string) string {
	for _, edition := range []struct{ key, folder string }{
		{`Software\NyaTerm`, "NyaTerm"},
		{`Software\NyaTermPreview`, "NyaTerm Preview"},
	} {
		dirs := []string{registeredDir(edition.key)}
		for _, root := range []string{
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"),
			os.Getenv("ProgramW6432"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"),
		} {
			dirs = append(dirs, filepath.Join(root, edition.folder))
		}
		for _, dir := range dirs {
			if filepath.IsAbs(dir) {
				path := filepath.Join(dir, "NyaTerm.exe")
				if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
					return path
				}
			}
		}
	}
	return ""
}

func nyaRegisteredDir(path string) string {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	dir, _, _ := key.GetStringValue("InstallDir")
	return dir
}
