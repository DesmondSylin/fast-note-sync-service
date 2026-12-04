package websocket_router

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dao"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
	"github.com/lxzan/gws"
	"go.uber.org/zap"
)

type sysTestHost struct{ pkgapp.AppContainer }

func (*sysTestHost) Logger() *zap.Logger                                               { return zap.NewNop() }
func (*sysTestHost) IsProductionMode() bool                                            { return false }
func (*sysTestHost) IsReturnSuccess() bool                                             { return true }
func (*sysTestHost) GetAuthTokenKey() string                                           { return "sys-test-key" }
func (*sysTestHost) Version() pkgapp.VersionInfo                                       { return pkgapp.VersionInfo{Version: "test"} }
func (*sysTestHost) Validator() pkgapp.ValidatorInterface                              { return nil }
func (*sysTestHost) SubmitTask(c context.Context, f func(context.Context) error) error { return f(c) }
func (*sysTestHost) SubmitTaskAsync(c context.Context, f func(context.Context) error) error {
	return f(c)
}

type sysTestVaults struct{ service.VaultService }

func (*sysTestVaults) GetByName(_ context.Context, _ int64, name string) (*domain.Vault, error) {
	if name == "A" {
		return &domain.Vault{ID: 10}, nil
	}
	if name == "B" {
		return &domain.Vault{ID: 20}, nil
	}
	return nil, fmt.Errorf("unknown vault")
}

type sysTestEvents struct {
	gws.BuiltinEventHandler
	frames chan []byte
}

func (e *sysTestEvents) OnMessage(_ *gws.Conn, m *gws.Message) {
	defer m.Close()
	e.frames <- append([]byte(nil), m.Bytes()...)
}

type sysWireClient struct {
	conn   *gws.Conn
	events *sysTestEvents
	t      *testing.T
}

func (c *sysWireClient) next() []byte {
	c.t.Helper()
	select {
	case frame := <-c.events.frames:
		return frame
	case <-time.After(3 * time.Second):
		c.t.Fatal("response timeout")
		return nil
	}
}
func (c *sysWireClient) request(action string, payload any) map[string]any {
	c.t.Helper()
	raw, _ := json.Marshal(payload)
	if err := c.conn.WriteMessage(gws.OpcodeText, append([]byte(action+"|"), raw...)); err != nil {
		c.t.Fatal(err)
	}
	return c.response()
}
func (c *sysWireClient) response() map[string]any {
	c.t.Helper()
	raw := c.next()
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		parts = []string{"", string(raw)}
	}
	if parts[0] == "SettingRePush" {
		c.t.Fatal("Sys denial triggered SettingRePush")
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(parts[1]), &result); err != nil {
		c.t.Fatal(err)
	}
	return result
}
func (c *sysWireClient) binary(prefix, id, hash string, index uint32, bytes []byte) map[string]any {
	c.t.Helper()
	frame := make([]byte, 106+len(bytes))
	copy(frame, prefix)
	copy(frame[2:], id)
	binary.BigEndian.PutUint32(frame[38:42], index)
	copy(frame[42:106], hash)
	copy(frame[106:], bytes)
	if err := c.conn.WriteMessage(gws.OpcodeBinary, frame); err != nil {
		c.t.Fatal(err)
	}
	return c.response()
}
func newSysWire(t *testing.T, configure ...func(*app.App, *pkgapp.WebsocketServer)) (*SystemWSHandler, *service.SysSync, func(string, string) *sysWireClient) {
	t.Helper()
	root := t.TempDir()
	queue := false
	d := dao.New(nil, context.Background(), dao.WithConfig(&config.DatabaseConfig{Type: "sqlite", Path: filepath.Join(root, "db.sqlite3"), EnableWriteQueue: &queue}))
	repo := dao.NewSystemFileRepository(d)
	svc := &service.SysSync{Repository: repo, Blobs: &service.SysBlobStore{Root: root, Repository: repo, Locks: &systemsync.BlobLocks{}}, UnitMaxSize: 2 * 1024 * 1024, KeepVersions: 1}
	settings := dao.NewSettingRepository(d)
	a := &app.App{Repositories: &app.Repositories{SystemFileRepo: repo, SettingRepo: settings}, Services: &app.Services{SystemFileService: svc, VaultService: &sysTestVaults{}}}
	a.SettingService = service.NewSettingService(settings, a.VaultService, nil, &service.ServiceConfig{})
	h := NewSystemWSHandler(a)
	host := &sysTestHost{}
	server := pkgapp.NewWebsocketServer(pkgapp.WSConfig{}, host)
	server.UseUserVerify(func(_ *pkgapp.WebsocketClient, _ int64) (*pkgapp.UserSelectEntity, error) {
		return &pkgapp.UserSelectEntity{Nickname: "test"}, nil
	})
	server.UseTokenVerify(func(_ context.Context, _ int64, _ int64, nonce, _, _, _, _, _ string) (string, string, error) {
		parts := strings.SplitN(nonce, "|", 2)
		return parts[0], parts[1], nil
	})
	server.UseInterceptor(func(c *pkgapp.WebsocketClient, m *pkgapp.WebSocketMessage) bool {
		return checkAuth(c, m, zap.NewNop()) && checkVaultAccess(c, m, zap.NewNop()) && checkRBAC(c, m, zap.NewNop())
	})
	for _, action := range SysActions {
		server.Use(action, h.Handle)
	}
	server.UseBinary("01", h.Upload)
	server.Use("SettingModify", NewSettingWSHandler(a).SettingModify)
	for _, setup := range configure {
		setup(a, server)
	}
	router := gin.New()
	router.GET("/ws", server.Run())
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)
	return h, svc, func(scope, vaults string) *sysWireClient {
		t.Helper()
		events := &sysTestEvents{frames: make(chan []byte, 16)}
		conn, _, err := gws.NewClient(events, &gws.ClientOption{Addr: strings.Replace(httpServer.URL, "http://", "ws://", 1) + "/ws?client=obsidian&lang=en"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.NetConn().Close() })
		go conn.ReadLoop()
		token, err := pkgapp.NewTokenManager(pkgapp.TokenConfig{SecretKey: host.GetAuthTokenKey(), Expiry: time.Hour}).Generate(1, "test", "", 1, scope+"|"+vaults)
		if err != nil {
			t.Fatal(err)
		}
		if err = conn.WriteMessage(gws.OpcodeText, []byte("Authorization|"+token)); err != nil {
			t.Fatal(err)
		}
		client := &sysWireClient{conn, events, t}
		if client.response()["status"] != true {
			t.Fatal("auth failed")
		}
		return client
	}
}
func TestSysHandlersPermissionsOwnershipAndChunks(t *testing.T) {
	_, svc, connect := newSysWire(t)
	ctx := context.Background()
	p, err := svc.CreateProfile(ctx, 1, 10, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	full := connect("", "")
	invalid := full.request("SysUnitPrepare", map[string]any{"vault": "A", "context": "invalid-number", "files": []map[string]any{{"mtime": 0.5}}})
	if invalid["status"] != false || invalid["context"] != "invalid-number" {
		t.Fatal("invalid payload lost correlation", invalid)
	}
	for _, test := range []struct {
		scope, action string
		payload       map[string]any
	}{
		{"f:file_w", "SysProfileList", map[string]any{"vault": "A"}},
		{"f:config_r", "SysProfileCreate", map[string]any{"vault": "A", "name": "denied"}},
		{"", "SysProfileList", map[string]any{}},
		{"", "SysUnitList", map[string]any{"vault": "B", "profile_id": p.ID}},
	} {
		client := connect(test.scope, "")
		if client.request(test.action, test.payload)["status"] != false {
			t.Fatal("accepted denied request", test.action)
		}
	}
	if full.request("SysProfileList", map[string]any{"vault": "A"})["status"] != true {
		t.Fatal("normal list failed")
	}
	raw := make([]byte, sysChunkSize+4)
	for i := range raw {
		raw[i] = byte(i % 251)
	}
	hash := systemsync.Hash(raw)
	manifest := map[string]any{"vault": "A", "profile_id": p.ID, "category": "snippets", "unit_key": "snippets/a.css", "config_dir": ".obsidian", "event": "upload", "files": []map[string]any{{"rel_path": "a.css", "blob_hash": hash, "size": len(raw)}}}
	result := full.request("SysUnitPrepare", manifest)
	if result["status"] != true {
		t.Fatal(result)
	}
	session := result["data"].(map[string]any)["session_id"].(string)
	other := connect("", "")
	if other.binary("01", session, hash, 0, raw[:sysChunkSize])["status"] != false {
		t.Fatal("foreign connection accepted")
	}
	denied := connect("f:file_w", "")
	if denied.binary("01", session, hash, 0, raw[:sysChunkSize])["status"] != false {
		t.Fatal("file_w accepted system binary")
	}
	if full.binary("01", "00000000-0000-0000-0000-000000000000", hash, 0, raw[:sysChunkSize])["status"] != false {
		t.Fatal("unprepared session accepted")
	}
	if full.binary("01", session, hash, 0, raw[:sysChunkSize])["status"] != true {
		t.Fatal("first chunk failed")
	}
	if _, err = svc.Repository.GetBlob(ctx, 1, hash); err == nil {
		t.Fatal("partial blob published")
	}
	if full.binary("01", session, hash, 1, raw[sysChunkSize:])["status"] != true {
		t.Fatal("final chunk failed")
	}
	stored, err := svc.ReadBlob(ctx, 1, hash)
	if err != nil || systemsync.Hash(stored) != hash {
		t.Fatal("assembled blob differs", err)
	}
	committed := full.request("SysUnitCommit", manifest)
	if committed["status"] != true {
		t.Fatal(committed)
	}
	version := committed["data"].(map[string]any)["version"].(map[string]any)["id"]
	if full.request("SysUnitManifest", map[string]any{"vault": "B", "version_id": version})["status"] != false {
		t.Fatal("foreign vault version accepted")
	}
	// A restricted connection cannot borrow a session authorized for another vault.
	restricted := connect("", "B")
	if restricted.binary("01", session, hash, 0, raw[:sysChunkSize])["status"] != false {
		t.Fatal("foreign vault session accepted")
	}
	// Disconnect during a new upload leaves no stored blob.
	raw2 := append([]byte(nil), raw...)
	raw2[0]++
	hash2 := systemsync.Hash(raw2)
	manifest["files"] = []map[string]any{{"rel_path": "a.css", "blob_hash": hash2, "size": len(raw2)}}
	interrupted := connect("", "")
	prepared := interrupted.request("SysUnitPrepare", manifest)
	sid := prepared["data"].(map[string]any)["session_id"].(string)
	if interrupted.binary("01", sid, hash2, 0, raw2[:sysChunkSize])["status"] != true {
		t.Fatal("partial upload failed")
	}
	interrupted.conn.NetConn().Close()
	if _, err = svc.Repository.GetBlob(ctx, 1, hash2); err == nil {
		t.Fatal("disconnect created blob")
	}
}

func (v *sysTestVaults) GetOrCreate(ctx context.Context, uid int64, name string) (*domain.Vault, error) {
	return v.GetByName(ctx, uid, name)
}
func (v *sysTestVaults) MustGetID(ctx context.Context, uid int64, name string) (int64, error) {
	vault, err := v.GetByName(ctx, uid, name)
	if err != nil {
		return 0, err
	}
	return vault.ID, nil
}

func (*sysTestHost) SyncChunkNums() (int, int)   { return 10, 10 }
func (*sysTestHost) PipelineWindows() (int, int) { return 1, 1 }
func (*sysTestHost) SystemFileSyncLimit() int64  { return 2 * 1024 * 1024 }
