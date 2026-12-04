package websocket_router

import (
	v1 "github.com/haierkeys/fast-note-sync-service/internal/proto/v1"
	"google.golang.org/protobuf/proto"
	"testing"
)

func TestSysMapperRoundTrip(t *testing.T) {
	request := &v1.SysRequest{Vault: "vault", ProfileId: 42, ConfigDir: ".custom", Files: []*v1.SysFile{{RelPath: "a.txt", BlobHash: "hash", Size: 9}}}
	encoded, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Vault     string
		ProfileID int64  `json:"profile_id"`
		ConfigDir string `json:"config_dir"`
		Files     []struct {
			RelPath string `json:"rel_path"`
			Size    int64
		}
	}
	ok, err := DeReceiveProtobufToDTO("SysUnitPrepare", encoded, &decoded)
	if !ok || err != nil || decoded.ProfileID != 42 || decoded.ConfigDir != ".custom" || decoded.Files[0].RelPath != "a.txt" {
		t.Fatal(decoded, err)
	}
	response := map[string]any{"missing": []string{"hash"}, "session_id": "session", "version": map[string]any{"id": int64(12), "file_count": int64(2)}}
	encoded, err = enSendDataPayload("SysUnitPrepareAck", response)
	if err != nil {
		t.Fatal(err)
	}
	var out v1.SysResponse
	if err = proto.Unmarshal(encoded, &out); err != nil {
		t.Fatal(err)
	}
	if out.SessionId != "session" || len(out.Missing) != 1 || out.Version.Id != 12 || out.Version.FileCount != 2 {
		t.Fatal(&out)
	}
}
