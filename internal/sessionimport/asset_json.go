package sessionimport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"octays/internal/serial"
)

// Some asset exporters store the connection model as a JSON string inside
// the outer JSON document, others write the same model inline.
func decodeAssetConfig(raw json.RawMessage, target any) error {
	if firstJSONByte(raw) == '"' {
		var inner string
		if err := json.Unmarshal(raw, &inner); err != nil {
			return err
		}
		raw = []byte(inner)
	}
	return json.Unmarshal(raw, target)
}

func readSessionJSON(path string, target any) error {
	data, err := readFileBytes(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(bytes.TrimPrefix(data, []byte(bom)), target)
}

type assetFolder[ID comparable] struct {
	Name   string
	Parent ID
}

func assetGroupPath[ID comparable](folders map[ID]assetFolder[ID], id ID) string {
	var names []string
	var seen []ID
	for len(seen) < maxGroupDepth {
		folder, ok := folders[id]
		if !ok || slices.Contains(seen, id) {
			break
		}
		seen = append(seen, id)
		if folder.Name != "" {
			names = append(names, folder.Name)
		}
		id = folder.Parent
	}
	slices.Reverse(names)
	return strings.Join(names, "/")
}

// NyaTerm and OpsKat use the same field names and defaults for serial framing.
type assetSerial struct {
	BaudRate    int `json:"baud_rate"`
	DataBits    int `json:"data_bits"`
	Parity      string
	StopBits    string `json:"stop_bits"`
	FlowControl string `json:"flow_control"`
}

func (config assetSerial) setLine(entry *Entry) bool {
	if config.BaudRate == 0 {
		config.BaudRate = 115200
	}
	if config.DataBits == 0 {
		config.DataBits = 8
	}
	if config.StopBits == "" {
		config.StopBits = "1"
	}
	letter := map[string]string{"": "N", "none": "N", "odd": "O", "even": "E", "mark": "M", "space": "S"}[config.Parity]
	switch config.FlowControl {
	case "", "none":
	case "hardware":
		entry.Flow = "rtscts"
	case "software":
		entry.Flow = "xonxoff"
	default:
		return false
	}
	entry.Line = fmt.Sprintf("%d %d%s%s", config.BaudRate, config.DataBits, letter, config.StopBits)
	_, err := serial.ParseLine(entry.Line, serial.FlowNone)
	return letter != "" && err == nil
}
