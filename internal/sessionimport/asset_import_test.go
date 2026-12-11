package sessionimport

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
)

func TestHexHubReadsBothSSHExportsWithoutImportingProtectedFields(t *testing.T) {
	for _, data := range []string{
		`{"version":1,"assetType":2,"data":[{"name":"web","dirPath":"/Lab/Web/","type":2,"data":{"name":"web","host":"web.test","port":"2201","user":"ops","password":"ciphertext"}},{"type":0},{"type":4}]}`,
		`{"version":1,"list":[{"name":"web","dirPath":"/Lab/Web/","type":"2","data":"{\"host\":\"web.test\",\"port\":2201,\"user\":\"ops\",\"password\":\"ciphertext\"}"},{"type":2,"delFlag":"all"},{"type":4}]}`,
	} {
		path := write(t, t.TempDir(), "HexHub-Assets.json", []byte(data))
		got, err := Parse(HexHub, []string{path})
		if err != nil || len(got.Entries) != 1 || got.Skipped != 1 || got.PlainSecrets != 0 {
			t.Fatalf("got %+v, %v", got, err)
		}
		want := Entry{Name: "web", Group: "Lab/Web", Host: "web.test", Port: 2201, User: "ops", Source: "HexHub-Assets.json"}
		if got.Entries[0] != want {
			t.Errorf("entry = %+v", got.Entries[0])
		}
	}
}

func TestHexHubResolvesUsernameFromSharedAccount(t *testing.T) {
	data := `{"list":[{"name":"web","type":2,"data":{"host":"web.test","authType":5,"passwordPairId":"ops"}},
		{"type":19,"id":"ops","data":{"username":"alice","password":"ciphertext"}}]}`
	got, err := ParseHexHub(write(t, t.TempDir(), "accounts.json", []byte(data)))
	if err != nil || len(got.Entries) != 1 || got.Entries[0].User != "alice" || got.Entries[0].Password != "" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestOpsKatReadsNestedGroupsAndAssetConfigs(t *testing.T) {
	data := `{"version":"1.0","groups":[{"ID":2,"ParentID":1,"Name":"West"},{"ID":1,"Name":"Office"}],"assets":[
		{"Name":"jump","Type":"ssh","GroupID":2,"Config":"{\"host\":\"jump.test\",\"port\":2222,\"username\":\"ops\",\"auth_type\":\"key\",\"startup_command\":\"pwd\"}"},
		{"Name":"win","Type":"rdp","GroupID":1,"Config":"{\"host\":\"win.test\",\"username\":\"ana\",\"domain\":\"CORP\"}"},
		{"Name":"display","Type":"vnc","Config":"{\"host\":\"desk.test\",\"port\":5902}"},
		{"Name":"console","Type":"serial","Config":"{\"port_path\":\"COM3\",\"baud_rate\":9600,\"data_bits\":7,\"parity\":\"even\",\"stop_bits\":\"2\",\"flow_control\":\"hardware\"}"},
		{"Type":"database"},{"Type":"ssh","Config":"malformed"}]}`
	got, err := Parse(OpsKat, []string{write(t, t.TempDir(), "ops.json", []byte(data))})
	if err != nil || len(got.Entries) != 4 || got.Skipped != 1 || got.Keys != 1 || len(got.Warnings) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	ssh, rdp, vnc, line := got.Entries[0], got.Entries[1], got.Entries[2], got.Entries[3]
	if ssh.Group != "Office/West" || ssh.Host != "jump.test" || ssh.Command != "pwd" || ssh.Port != 2222 || ssh.User != "ops" || rdp.Protocol != RDP || rdp.User != `CORP\ana` || vnc.Protocol != VNC || vnc.Port != 5902 || line.Host != "COM3" || line.Line != "9600 7E2" || line.Flow != "rtscts" {
		t.Fatalf("entries = %+v", got.Entries)
	}
}

func TestNyaTermKeepsConnectionAndAccountPasswordsDistinct(t *testing.T) {
	data := `{"version":1,"passwords":[{"ref":"ops","username":"alice","password":"shared"}],"sessions":[
		{"name":"a","type":"ssh","host":"a.test","group_path":["Lab","Web"],"auth":{"mode":"password","account_ref":"ops","password_source":"account"}},
		{"name":"b","type":"ssh","host":"b.test","auth":{"mode":"password","account_ref":"ops","password_source":"connection","password":"individual"}},
		{"name":"c","type":"ssh","host":"c.test","username":"bob","auth":{"mode":"password","password_ref":"ops"}},
		{"name":"console","type":"serial","port_name":"COM1"},
		{"name":"router","type":"telnet","host":"router.test","port":2323},
		{"name":"local","type":"local_terminal"}]}`
	got, err := Parse(NyaTerm, []string{write(t, t.TempDir(), "nya.json", []byte(data))})
	if err != nil || len(got.Entries) != 5 || got.PlainSecrets != 3 || got.Skipped != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	a, b, c, line, telnet := got.Entries[0], got.Entries[1], got.Entries[2], got.Entries[3], got.Entries[4]
	if a.Group != "Lab/Web" || a.User != "alice" || a.Password != "shared" || b.User != "alice" || b.Password != "individual" || c.User != "bob" || c.Password != "shared" || line.Protocol != Serial || line.Line != "115200 8N1" || telnet.Protocol != Telnet || telnet.Port != 2323 {
		t.Fatalf("entries = %+v", got.Entries)
	}
}

func TestNyaBackupReplyReadsOnlySessionMetadata(t *testing.T) {
	body, err := json.Marshal(map[string]any{"snapshot": map[string]any{"entities": map[string]string{
		"sessions":  `{"groups":[{"id":"a","name":"Lab"}],"connections":[{"name":"host","type":"ssh","host":"vm.test","group_id":"a","auth":{"mode":"password","password":"hidden"}}]}`,
		"passwords": `{"passwords":[]}`,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	frame := binary.LittleEndian.AppendUint64([]byte{0}, uint64(len(body)))
	frame = append(frame, body...)
	got, err := readNyaReply(bytes.NewReader(frame), "test.nya")
	if err != nil || len(got.Entries) != 1 || got.Entries[0].Group != "Lab" || got.Entries[0].Password != "" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := readNyaReply(bytes.NewReader(frame[:10]), "bad.nya"); err == nil {
		t.Fatal("accepted truncated reply")
	}
	if _, err := readNyaReply(bytes.NewReader([]byte{1}), "bad.nya"); !errors.Is(err, ErrNyaBackupPassword) {
		t.Fatal("missing unlock error")
	}
}

func TestAssetImportsRejectWrongFileOrVersion(t *testing.T) {
	for _, tc := range []struct {
		client Client
		data   string
	}{
		{HexHub, `{"sessions":[]}`}, {OpsKat, `{"groups":[]}`}, {OpsKat, `{"format":"opskat-encrypted-backup","version":1}`},
		{NyaTerm, `{"version":2,"sessions":[]}`}, {NyaTerm, `{"assets":[]}`},
	} {
		if _, err := Parse(tc.client, []string{write(t, t.TempDir(), "other.json", []byte(tc.data))}); err == nil {
			t.Errorf("%v accepted %s", tc.client, tc.data)
		}
	}
}
