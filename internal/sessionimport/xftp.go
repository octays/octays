package sessionimport

import (
	"strconv"
	"strings"
)

// XftpWarningReason identifies the two application-owned diagnostics for a
// malformed Xftp session. Error keeps the existing English parser diagnostic.
type XftpWarningReason uint8

const (
	XftpMissingHost XftpWarningReason = iota + 1
	XftpInvalidPort
)

func (reason XftpWarningReason) Error() string {
	switch reason {
	case XftpMissingHost:
		return "not an Xftp session: missing connection host"
	case XftpInvalidPort:
		return "invalid Xftp port"
	default:
		return "invalid Xftp session"
	}
}

// XftpWarning carries the original source name so callers can localize the
// reason, not the file name or an arbitrary operating-system error.
type XftpWarning struct {
	Source string
	Reason XftpWarningReason
}

// XftpWarningAt returns typed detail for a warning, if the warning is one of
// the two Xftp parser diagnostics. Warnings itself remains the English text.
func (result Result) XftpWarningAt(index int) (XftpWarning, bool) {
	warning, ok := result.xftpWarnings[index]
	return warning, ok
}

// ParseXftp reads .xfp profiles or an exported .xts archive. Only connection
// details are imported, never saved credentials.
func ParseXftp(path string) (Result, error) {
	profile := netSarangProfile{"Xftp", ".xfp", parseXftpSession}
	return profile.read(path)
}

func parseXftpSession(result *Result, text, name, group, source string) error {
	file := parseINI(text)
	connection, ok := file.section("CONNECTION")
	if !ok || connection.values["host"] == "" {
		return XftpMissingHost
	}
	fields := connection.values
	entry := Entry{
		Name: name, Group: group, Source: source, Host: fields["host"],
		User: fields["username"],
	}
	if raw := fields["port"]; raw != "" {
		port, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || port == 0 {
			return XftpInvalidPort
		}
		entry.Port = int(port)
	}
	// Xftp profiles use numeric protocol IDs as well as protocol names. An
	// SFTP session is an SSH host. FTP sessions and unknown protocols are
	// skipped: Octays has no FTP, and plain FTP is never inferred from a port.
	switch strings.ToUpper(fields["protocol"]) {
	case "1", "SFTP":
		auth, _ := file.section("CONNECTION:AUTHENTICATION")
		if entry.User == "" {
			entry.User = auth.values["username"]
		}
		if fields["userkey"] != "" || auth.values["userkey"] != "" {
			result.Keys++
		}
	default:
		result.Skipped++
		return nil
	}
	result.add(entry)
	return nil
}
