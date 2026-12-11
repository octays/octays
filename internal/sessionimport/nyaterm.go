package sessionimport

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

type nyaAccount struct {
	Ref, Username, Password string
}

type nyaSession struct {
	assetSerial
	Type, Name, Host, Username, Domain string
	Port                               int
	GroupPath                          []string `json:"group_path"`
	GroupID                            string   `json:"group_id"`
	PortName                           string   `json:"port_name"`
	Auth                               struct {
		Mode, Password string
		AccountRef     string `json:"account_ref"`
		PasswordRef    string `json:"password_ref"`
		PasswordSource string `json:"password_source"`
	}
	PostLogin struct {
		Enabled bool
		Command string
	} `json:"post_login"`
}

// ParseNyaTerm reads NyaTerm's version 1 session interchange format.
func ParseNyaTerm(path string) (Result, error) {
	var export struct {
		Version   *int
		Passwords []nyaAccount
		Sessions  []json.RawMessage
	}
	if err := readSessionJSON(path, &export); err != nil {
		return Result{}, err
	}
	if export.Sessions == nil || export.Version != nil && *export.Version != 1 {
		return Result{}, errors.New("choose a version 1 NyaTerm session JSON")
	}
	accounts := make(map[string]nyaAccount, len(export.Passwords))
	for _, account := range export.Passwords {
		ref := strings.TrimSpace(account.Ref)
		if _, exists := accounts[ref]; exists || ref == "" {
			return Result{}, errors.New("invalid or duplicate NyaTerm account reference")
		}
		accounts[ref] = account
	}
	return nyaSessions(export.Sessions, nil, accounts, filepath.Base(path)), nil
}

// A portable backup uses group IDs and stores credentials separately. Only
// the sessions entity is needed to migrate the saved connections.
func nyaSnapshotSessions(document string, source string) (Result, error) {
	var data struct {
		Connections []json.RawMessage
		Groups      []struct {
			ID, Name string
			ParentID string `json:"parent_id"`
		}
	}
	if err := json.Unmarshal([]byte(document), &data); err != nil || data.Connections == nil {
		return Result{}, errors.New("invalid NyaTerm backup sessions")
	}
	groups := make(map[string]assetFolder[string], len(data.Groups))
	for _, g := range data.Groups {
		if g.ID != "" {
			groups[g.ID] = assetFolder[string]{clean(g.Name, maxNameLength), g.ParentID}
		}
	}
	return nyaSessions(data.Connections, groups, nil, source), nil
}

func nyaSessions(records []json.RawMessage, groups map[string]assetFolder[string], accounts map[string]nyaAccount, source string) Result {
	var result Result
	for _, raw := range records {
		if len(result.Entries) >= MaxEntries {
			result.warn("%s: more than %d sessions; the rest were not read", source, MaxEntries)
			break
		}
		var session nyaSession
		if err := json.Unmarshal(raw, &session); err != nil {
			result.warn("%s: unreadable session", source)
			continue
		}
		group, _ := netcattyGroup(strings.Join(session.GroupPath, "/"))
		if groups != nil {
			group = assetGroupPath(groups, session.GroupID)
		}
		entry := Entry{Name: session.Name, Host: session.Host, Port: session.Port, User: session.Username, Group: group, Source: source}
		switch session.Type {
		case "ssh":
			if entry.User == "" {
				entry.User = "root"
			}
			if session.PostLogin.Enabled {
				entry.Command = session.PostLogin.Command
			}
			if session.Auth.Mode == "key" {
				result.Keys++
			}
			if accounts != nil {
				session.applyAccount(&entry, accounts, &result)
			}
		case "telnet":
			entry.Protocol = Telnet
		case "serial":
			entry.Protocol, entry.Host = Serial, session.PortName
			if !session.setLine(&entry) {
				result.Skipped++
				continue
			}
		case "rdp":
			entry.Protocol, entry.User = RDP, rdpDomainUser(entry.User, session.Domain)
		case "vnc":
			entry.Protocol = VNC
		default:
			result.Skipped++
			continue
		}
		if entry.Password != "" {
			result.PlainSecrets++
		}
		result.add(entry)
	}
	return result
}

func (session nyaSession) applyAccount(entry *Entry, accounts map[string]nyaAccount, result *Result) {
	auth := session.Auth
	account, ok := accounts[strings.TrimSpace(auth.AccountRef)]
	if auth.AccountRef != "" && !ok {
		result.warn("%s: session refers to a missing account", entry.Source)
		return
	}
	if account.Username != "" {
		entry.User = account.Username
	}
	if auth.Mode != "password" {
		return
	}
	switch {
	case auth.PasswordSource == "account":
		entry.Password = account.Password
	case auth.PasswordRef != "":
		saved, ok := accounts[strings.TrimSpace(auth.PasswordRef)]
		if !ok {
			result.warn("%s: session refers to a missing password", entry.Source)
			return
		}
		entry.Password = saved.Password
	default:
		entry.Password = auth.Password
	}
}
