package sessionimport

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
)

type hexAsset struct {
	Type              *lenientInt
	ID, Name, DirPath string
	DelFlag           json.RawMessage
	Data              json.RawMessage
}

// ParseHexHub reads SSH configuration exports and the newer mixed asset exports.
// The SSH model contains connection metadata alongside protected credential fields.
func ParseHexHub(path string) (Result, error) {
	raw, err := readFileBytes(path)
	if err != nil {
		return Result{}, err
	}
	raw = bytes.TrimPrefix(raw, []byte(bom))
	var assets []hexAsset
	if firstJSONByte(raw) == '[' {
		err = json.Unmarshal(raw, &assets)
	} else {
		var export struct{ Data, List, Assets []hexAsset }
		err = json.Unmarshal(raw, &export)
		switch {
		case export.Data != nil:
			assets = export.Data
		case export.List != nil:
			assets = export.List
		default:
			assets = export.Assets
		}
	}
	if err != nil || assets == nil {
		return Result{}, errors.New("choose a HexHub asset JSON exported without a file password")
	}
	// A shared account is a separate asset and can follow its SSH session.
	usernames := make(map[string]string)
	for _, asset := range assets {
		if asset.Type == nil || *asset.Type != 19 || asset.deleted() || asset.ID == "" {
			continue
		}
		var account struct{ Username string }
		if decodeAssetConfig(asset.Data, &account) == nil {
			usernames[asset.ID] = account.Username
		}
	}
	var result Result
	source := filepath.Base(path)
	for _, asset := range assets {
		if len(result.Entries) >= MaxEntries {
			result.warn("%s: more than %d sessions; the rest were not read", source, MaxEntries)
			break
		}
		if asset.deleted() {
			continue
		}
		if asset.Type == nil {
			result.warn("%s: asset has no type", source)
			continue
		}
		switch *asset.Type {
		case 0, 1, 19:
			continue // folders, keys and shared credentials
		case 2:
		default:
			result.Skipped++
			continue
		}
		var model struct {
			Name, Host, User string
			Port, AuthType   lenientInt
			PasswordPairID   string
		}
		if err := decodeAssetConfig(asset.Data, &model); err != nil {
			result.warn("%s: unreadable SSH configuration", source)
			continue
		}
		if model.AuthType == 5 && model.PasswordPairID != "" {
			if user := usernames[model.PasswordPairID]; user != "" {
				model.User = user
			}
		}
		name := asset.Name
		if name == "" {
			name = model.Name
		}
		if model.AuthType == 1 || model.AuthType == 3 {
			result.Keys++
		}
		group, _ := netcattyGroup(asset.DirPath)
		result.add(Entry{Source: source, Name: name, Group: group, Host: model.Host, Port: int(model.Port), User: model.User})
	}
	return result, nil
}

func (asset hexAsset) deleted() bool {
	switch string(asset.DelFlag) {
	case "true", `"all"`, `"deleted"`, `"true"`:
		return true
	}
	return false
}
