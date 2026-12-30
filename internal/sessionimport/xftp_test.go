package sessionimport

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

const xftpSFTP = "[Connection]\r\nHost=files.example.test\r\nProtocol=1\r\nPort=2222\r\nUserName=ops\r\nDescription=生产\\n文件\r\nPassword=ignored\r\nUserKey=id_test\r\n[Proxy]\r\nHost=proxy.example.test\r\nUserName=proxy\r\n"
const xftpFTP = "[Connection]\r\nHost=download.example.test\r\nProtocol=0\r\nAnonymous=TRUE\r\nAnonymousPasswd=ignored\r\n"

func TestXftpMixedExportKeepsOnlySelectedClient(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.XTS")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(out)
	for name, text := range map[string]string{
		"Xftp\\生产\\文件.XFP":    xftpSFTP,
		"Xftp/下载.xfp":         xftpFTP,
		"Xftp/invalid.xfp":    "[Connection]\nHost=bad.example.test\nProtocol=FTP\nPort=65536",
		"Xftp/unknown.xfp":    "[Connection]\nHost=unknown.example.test\nProtocol=99\nPort=21",
		"Xshell/terminal.xsh": xshellSession,
		"xts.zcf":             "metadata",
	} {
		member, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write(utf16le(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}

	// FTP and unknown protocols are skipped here; Octays has no FTP sessions.
	result, err := Parse(Xftp, []string{path})
	if err != nil || len(result.Entries) != 1 || result.Skipped != 2 || len(result.Warnings) != 1 || result.Keys != 1 {
		t.Fatalf("Xftp export: %+v, %v", result, err)
	}
	for _, e := range result.Entries {
		if e.Password != "" || e.SSHSettings != nil {
			t.Fatal("imported credentials")
		}
		if e.Name != "文件" || e.Protocol != SSH || e.Host != "files.example.test" || e.Port != 2222 || e.User != "ops" || e.Group != "Xftp/生产" {
			t.Errorf("SFTP: %+v", e)
		}
	}
	if detail, ok := result.XftpWarningAt(0); !ok || detail.Reason != XftpInvalidPort || detail.Source != "Xftp/invalid.xfp" {
		t.Errorf("warning detail: %+v, %t", detail, ok)
	}
	other, err := ParseXshell(path)
	if err != nil || len(other.Entries) != 1 || other.Entries[0].Name != "terminal" || other.Entries[0].Password != "" {
		t.Fatalf("Xshell export: %+v, %v", other, err)
	}
}

func TestXftpSingleFiles(t *testing.T) {
	dir := t.TempDir()
	path := write(t, dir, "backup.xfp", []byte("[Connection]\nHost=backup.example.test\nProtocol=SFTP\nPort=21\n[Connection:Authentication]\nUserName=backup\nPassword=ignored"))
	result, err := ParseXftp(path)
	if err != nil || len(result.Entries) != 1 || len(result.Warnings) != 0 {
		t.Fatalf("%+v, %v", result, err)
	}
	if e := result.Entries[0]; e.Group != "" || e.Protocol != SSH || e.Port != 21 || e.User != "backup" || e.Password != "" || e.Name != "backup" {
		t.Fatalf("SFTP on a nonstandard port: %+v", e)
	}

	ftp := write(t, dir, "mirror.xfp", []byte("[Connection]\nHost=mirror.example.test\nProtocol=FTP\nPort=21"))
	broken := write(t, dir, "broken.xfp", []byte("[Connection]\nProtocol=SFTP\n"))
	result, err = Parse(Xftp, []string{path, ftp, broken})
	// An FTP session is skipped without a warning; a file without a host is
	// reported with typed detail so the import screen can name the reason.
	if err != nil || len(result.Entries) != 1 || result.Skipped != 1 || len(result.Warnings) != 1 {
		t.Fatalf("partial import: %+v, %v", result, err)
	}
	if detail, ok := result.XftpWarningAt(0); !ok || detail.Reason != XftpMissingHost || detail.Source != "broken.xfp" {
		t.Errorf("warning detail: %+v, %t", detail, ok)
	}
	// There is no folder import for Xftp: a folder is not a session file.
	if _, err := ParseXftp(dir); err == nil || err.Error() != "not a regular session file" {
		t.Errorf("folder: %v", err)
	}
}
