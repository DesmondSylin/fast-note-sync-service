package websocket_router

import (
	"context"
	"embed"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
	"github.com/lxzan/gws"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestLegacySettingsIsolation(t *testing.T) {
	t.Chdir(t.TempDir())
	h, svc, connect := newSysWire(t)
	ctx := context.Background()
	p, err := svc.CreateProfile(ctx, 1, 10, "isolated")
	if err != nil {
		t.Fatal(err)
	}
	wire := connect("", "")
	for _, path := range []string{"app.json", "_localStorage/pdfjs.history"} {
		response := wire.request("SettingModify", map[string]any{"vault": "A", "path": path, "pathHash": path, "content": "legacy", "contentHash": "legacy-hash", "ctime": 1, "mtime": 2})
		if response["status"] != true {
			t.Fatal(response)
		}
		stored, err := h.App.SettingRepo.GetByPathHash(ctx, path, 10, 1)
		if err != nil || stored.Content != "legacy" {
			t.Fatal(stored, err)
		}
	}
	units, err := svc.Repository.ListUnits(ctx, 1, 10, p.ID, true)
	if err != nil || len(units) != 0 {
		t.Fatal("legacy wrote profile", units, err)
	}
	raw := []byte("manual")
	hash := systemsync.Hash(raw)
	if err = svc.WriteBlob(ctx, 1, hash, raw); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Commit(ctx, 1, service.SysManifest{VaultID: 10, ProfileID: p.ID, Category: "system", UnitKey: "root/app.json", ConfigDir: ".obsidian", Event: "upload", Files: []domain.SysVersionFile{{RelPath: "app.json", BlobHash: hash, Size: int64(len(raw))}}}); err != nil {
		t.Fatal(err)
	}
	count, err := h.App.SettingRepo.ListCount(ctx, 10, 1, "")
	if err != nil || count != 2 {
		t.Fatal("manual changed legacy count", count, err)
	}
	for _, path := range []string{"app.json", "_localStorage/pdfjs.history"} {
		stored, err := h.App.SettingRepo.GetByPathHash(ctx, path, 10, 1)
		if err != nil || stored.Content != "legacy" {
			t.Fatal("manual changed legacy bytes", stored, err)
		}
	}
}

type legacyFileSink struct {
	service.FileService
	data []byte
}

func (s *legacyFileSink) WithClient(_, _, _ string) service.FileService { return s }
func (s *legacyFileSink) UploadComplete(_ context.Context, _ int64, p *dto.FileUpdateRequest) (bool, *dto.FileDTO, error) {
	data, err := os.ReadFile(p.SavePath)
	s.data = data
	return true, nil, err
}
func TestLegacyAttachmentBinaryChunksAndPermissions(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	cfgFile := filepath.Join(root, "config.yaml")
	if err := os.WriteFile(cfgFile, []byte("database:\n  type: sqlite\nuser-database:\n  type: sqlite\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := app.LoadConfig(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(filepath.Join(root, "app.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	real, err := app.NewApp(cfg, zap.NewNop(), db, embed.FS{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { real.Shutdown(context.Background()) })
	sink := &legacyFileSink{}
	id := "00000000-0000-0000-0000-000000000001"
	_, _, connect := newSysWire(t, func(a *app.App, server *pkgapp.WebsocketServer) {
		a.Infra = real.Infra
		a.FileService = sink
		handler := NewFileWSHandler(a)
		server.UseBinary("00", handler.FileUploadChunkBinary)
		server.Use("SetupAttachmentTest", func(c *pkgapp.WebsocketClient, _ *pkgapp.WebSocketMessage) {
			server.SetSession(c.User.ID, id, &FileUploadBinaryChunkSession{ID: id, Vault: "A", Path: "a.bin", PathHash: "a", ContentHash: "hash", Size: 6, TotalChunks: 2, ChunkSize: 3, SavePath: filepath.Join(root, "upload.tmp"), uploadedChunks: map[uint32]struct{}{}})
			c.ToResponse(code.Success, "SetupAttachmentTestAck")
		})
	})
	writer := connect("f:file_w", "")
	writer.request("SetupAttachmentTest", map[string]any{})
	send := func(client *sysWireClient, index uint32, data string) map[string]any {
		frame := make([]byte, 42+len(data))
		copy(frame, "00")
		copy(frame[2:], id)
		binary.BigEndian.PutUint32(frame[38:42], index)
		copy(frame[42:], data)
		if err := client.conn.WriteMessage(gws.OpcodeBinary, frame); err != nil {
			t.Fatal(err)
		}
		if client == writer && index == 1 {
			return map[string]any{"status": true}
		}
		return client.response()
	}
	denied := connect("f:config_w", "")
	if send(denied, 0, "abc")["status"] != false {
		t.Fatal("config_w allowed attachment write")
	}
	if send(writer, 1, "def")["status"] != true || send(writer, 0, "abc")["status"] != true {
		t.Fatal("chunk upload rejected")
	}
	if string(sink.data) != "abcdef" {
		t.Fatalf("assembled %q", sink.data)
	}
}
