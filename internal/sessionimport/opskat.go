package sessionimport

import (
	"encoding/json"
	"errors"
	"path/filepath"
)

// ParseOpsKat reads the unencrypted backup produced by the asset export dialog.
func ParseOpsKat(path string) (Result, error) {
	var backup struct {
		Format  string
		Version json.RawMessage
		Assets  []struct {
			Name, Type string
			GroupID    int64
			Config     json.RawMessage
		}
		Groups []struct {
			ID, ParentID int64
			Name         string
		}
	}
	if err := readSessionJSON(path, &backup); err != nil {
		return Result{}, err
	}
	if backup.Format == "opskat-encrypted-backup" {
		return Result{}, errors.New("choose an OpsKat backup exported without encryption or credentials")
	}
	if string(backup.Version) != `"1.0"` || backup.Assets == nil {
		return Result{}, errors.New("choose an OpsKat 1.0 backup containing assets")
	}
	groups := make(map[int64]assetFolder[int64], len(backup.Groups))
	for _, group := range backup.Groups {
		if group.ID > 0 {
			groups[group.ID] = assetFolder[int64]{clean(group.Name, maxNameLength), group.ParentID}
		}
	}
	var result Result
	source := filepath.Base(path)
	for _, asset := range backup.Assets {
		if len(result.Entries) >= MaxEntries {
			result.warn("%s: more than %d sessions; the rest were not read", source, MaxEntries)
			break
		}
		entry := Entry{Source: source, Name: asset.Name, Group: assetGroupPath(groups, asset.GroupID)}
		switch asset.Type {
		case "ssh":
			entry.Protocol = SSH
		case "rdp":
			entry.Protocol = RDP
		case "vnc":
			entry.Protocol = VNC
		case "serial":
			entry.Protocol = Serial
		default:
			result.Skipped++
			continue
		}
		var config struct {
			assetSerial
			Host, Username, Domain string
			Port                   int
			AuthType               string `json:"auth_type"`
			StartupCommand         string `json:"startup_command"`
			PortPath               string `json:"port_path"`
		}
		if err := decodeAssetConfig(asset.Config, &config); err != nil {
			result.warn("%s: unreadable asset configuration", source)
			continue
		}
		entry.Host, entry.Port, entry.User = config.Host, config.Port, config.Username
		switch entry.Protocol {
		case SSH:
			entry.Command = config.StartupCommand
			if config.AuthType == "key" {
				result.Keys++
			}
		case RDP:
			entry.User = rdpDomainUser(entry.User, config.Domain)
		case Serial:
			entry.Host = config.PortPath
			if !config.setLine(&entry) {
				result.Skipped++
				continue
			}
		}
		result.add(entry)
	}
	return result, nil
}
