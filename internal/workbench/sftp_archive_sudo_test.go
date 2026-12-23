package workbench

import (
	"context"
	"sync"
	"testing"
	"time"
)

// archiveSudoTestConn records the privileged commands an archive operation
// runs, as the real connection does through its sudo command channel.
type archiveSudoTestConn struct {
	*fakeConn

	mu            sync.Mutex
	sudoCommands  []string
	sudoPasswords []string
	calls         chan string
}

func (conn *archiveSudoTestConn) RunSudoCommand(_ context.Context, command, password string, _ int) ([]byte, error) {
	conn.mu.Lock()
	conn.sudoCommands = append(conn.sudoCommands, command)
	conn.sudoPasswords = append(conn.sudoPasswords, password)
	conn.mu.Unlock()
	conn.calls <- command
	return nil, nil
}

func (conn *archiveSudoTestConn) recorded() (commands, passwords []string) {
	conn.mu.Lock()
	defer conn.mu.Unlock()
	return append([]string(nil), conn.sudoCommands...), append([]string(nil), conn.sudoPasswords...)
}

func waitArchiveFinish(t *testing.T, state *State, session *Session, view *sftpView) {
	t.Helper()
	deadline := time.Now().Add(waitBudget())
	for time.Now().Before(deadline) {
		state.pumpSFTPArchive(session, view)
		if !view.extracting {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("archive operation did not finish")
}

func TestSFTPExtractRunsUnderPanelSudo(t *testing.T) {
	state, session, fake, _ := openTestSFTP(t)
	conn := &archiveSudoTestConn{fakeConn: fake, calls: make(chan string, 1)}
	session.conn = conn
	view := session.files
	view.setSudo("secret", true)
	if !view.sudo || view.sudoPassword != "secret" {
		t.Fatal("enabling sudo did not retain the password for host commands")
	}

	command := extractCommand(archiveZip, "/home/test/guide.zip", "/home/test/guide")
	state.startSFTPArchive(session, view, "/home/test", []string{"guide.zip"}, "guide", command, false)
	select {
	case got := <-conn.calls:
		if got != command {
			t.Fatalf("extract command = %q, want %q", got, command)
		}
	case <-time.After(waitBudget()):
		t.Fatal("extraction did not run a sudo command")
	}
	waitArchiveFinish(t, state, session, view)

	commands, passwords := conn.recorded()
	if len(commands) != 1 || passwords[0] != "secret" {
		t.Fatalf("sudo commands = %q, passwords = %q", commands, passwords)
	}
	fake.mu.Lock()
	plain := append([]string(nil), fake.commandCalls...)
	fake.mu.Unlock()
	if len(plain) != 0 {
		t.Fatalf("elevated extraction also ran unprivileged commands: %q", plain)
	}
}

func TestSFTPCompressRunsUnderPanelSudo(t *testing.T) {
	state, session, fake, _ := openTestSFTP(t)
	conn := &archiveSudoTestConn{fakeConn: fake, calls: make(chan string, 1)}
	session.conn = conn
	view := session.files
	view.setSudo("secret", true)

	command := compressCommand("/home/test", []string{"notes.txt"}, "/home/test/notes.tar.gz")
	state.startSFTPArchive(session, view, "/home/test", []string{"notes.txt"}, "notes.tar.gz", command, true)
	select {
	case got := <-conn.calls:
		if got != command {
			t.Fatalf("compress command = %q, want %q", got, command)
		}
	case <-time.After(waitBudget()):
		t.Fatal("compression did not run a privileged command")
	}
	waitArchiveFinish(t, state, session, view)
	commands, passwords := conn.recorded()
	if len(commands) != 1 || passwords[0] != "secret" {
		t.Fatalf("sudo commands = %q, passwords = %q", commands, passwords)
	}
}

func TestSFTPArchiveClearsSudoPasswordAndStaysUnprivilegedWhenOff(t *testing.T) {
	_, session, fake, _ := openTestSFTP(t)
	conn := &archiveSudoTestConn{fakeConn: fake, calls: make(chan string, 1)}
	session.conn = conn
	view := session.files
	view.setSudo("secret", true)
	view.setSudo("", false)
	if view.sudo || view.sudoPassword != "" {
		t.Fatal("disabling sudo kept its password")
	}

	fake.mu.Lock()
	fake.runCommand = func(context.Context, string, int) ([]byte, error) { return []byte("done"), nil }
	fake.mu.Unlock()
	output, err := runArchiveCommand(context.Background(), session.conn, "unzip archive.zip", view.sudoPassword, view.sudo)
	if err != nil || string(output) != "done" {
		t.Fatalf("unprivileged command = %q, %v", output, err)
	}
	commands, _ := conn.recorded()
	if len(commands) != 0 {
		t.Fatalf("disabled sudo ran privileged commands: %q", commands)
	}
}
