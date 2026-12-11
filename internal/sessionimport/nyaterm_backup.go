package sessionimport

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

var ErrNyaBackupPassword = errors.New("NyaTerm could not authenticate the backup")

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
	case "windows":
		for _, dir := range []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"), os.Getenv("ProgramFiles")} {
			if filepath.IsAbs(dir) {
				paths = append(paths, filepath.Join(dir, "NyaTerm", "NyaTerm.exe"))
			}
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

// ReadNyaTermBackup uses the installed NyaTerm snapshot decoder. Its binary
// stdin/stdout protocol carries the password and snapshot without temp files.
func ReadNyaTermBackup(ctx context.Context, executable, path string, password []byte) (Result, error) {
	if len(password) == 0 || len(password) > 4096 {
		return Result{}, ErrNyaBackupPassword
	}
	file, err := os.Open(path)
	if err != nil {
		return Result{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Result{}, err
	}
	if !info.Mode().IsRegular() || info.Size() < 13 || info.Size() > maxArchiveSize {
		return Result{}, errors.New("invalid NyaTerm backup size")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "--nyaterm-cloud-snapshot-decode-helper")
	cmd.WaitDelay = time.Second
	length := binary.LittleEndian.AppendUint32(nil, uint32(len(password)))
	size := binary.LittleEndian.AppendUint64(nil, uint64(info.Size()))
	cmd.Stdin = io.MultiReader(bytes.NewReader(length), bytes.NewReader(password), bytes.NewReader(size), io.LimitReader(file, info.Size()))
	output, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	result, err := readNyaReply(output, filepath.Base(path))
	if err != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if err != nil {
		return Result{}, err
	}
	return result, waitErr
}

func readNyaReply(reader io.Reader, source string) (Result, error) {
	var status [1]byte
	if _, err := io.ReadFull(reader, status[:]); err != nil {
		return Result{}, err
	}
	switch status[0] {
	case 0:
	case 1, 2:
		return Result{}, ErrNyaBackupPassword
	default:
		return Result{}, errors.New("unreadable NyaTerm snapshot")
	}
	var length uint64
	if err := binary.Read(reader, binary.LittleEndian, &length); err != nil {
		return Result{}, err
	}
	if length == 0 || length > 128<<20 {
		return Result{}, errors.New("invalid NyaTerm reply size")
	}
	body, err := io.ReadAll(io.LimitReader(reader, int64(length)+1))
	defer clear(body)
	if err != nil || uint64(len(body)) != length {
		return Result{}, errors.New("incomplete NyaTerm reply")
	}
	var reply struct {
		Snapshot struct{ Entities struct{ Sessions string } }
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return Result{}, errors.New("invalid NyaTerm reply")
	}
	return nyaSnapshotSessions(reply.Snapshot.Entities.Sessions, source)
}
