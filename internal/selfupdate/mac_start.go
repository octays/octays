package selfupdate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const macTransactionPrefix = ".octays-update-"
const macTransactionEnv = "OCTAYS_UPDATE_TRANSACTION"

// ConfirmMacStartup acknowledges this particular launch after its first window
// is ready. The helper supplies only a directory name beside the installed app.
func ConfirmMacStartup() error {
	name := os.Getenv(macTransactionEnv)
	if name == "" {
		return nil
	}
	os.Unsetenv(macTransactionEnv)
	if filepath.Base(name) != name || !strings.HasPrefix(name, macTransactionPrefix) {
		return errors.New("invalid update transaction")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// exe is <parent>/<bundle>/Contents/MacOS/<program>.
	parent := filepath.Join(filepath.Dir(exe), "..", "..", "..")
	file, err := os.OpenFile(filepath.Join(parent, name, "started"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	return file.Close()
}

// Let Launch Services make its normal launch decision. Waiting for open -W
// distinguishes an app that exited before showing a window from a slow start.
func (job Job) startMacUpdate(dir string) error {
	cmd := exec.Command("/usr/bin/open", "-W", "-n", "--env", macTransactionEnv+"="+filepath.Base(dir), job.Root)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(100 * time.Millisecond) //appaudit:allow polls the updated app's startup receipt until its first window, ended with the hand-over
	defer tick.Stop()
	receipt := filepath.Join(dir, "started")
	for {
		select {
		case err := <-done:
			if _, statErr := os.Stat(receipt); statErr == nil {
				return nil
			}
			if err != nil {
				return fmt.Errorf("opening the updated application: %w", err)
			}
			return errors.New("the updated application exited before opening its first window")
		case <-tick.C:
			if _, err := os.Stat(receipt); err == nil {
				// open is only a waiter. The application is owned by Launch Services.
				_ = cmd.Process.Kill()
				<-done
				return nil
			}
		}
	}
}
