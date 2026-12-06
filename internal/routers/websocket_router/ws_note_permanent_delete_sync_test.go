package websocket_router

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/model"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/lxzan/gws"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// noteSyncTestVaults is a one-vault VaultService stub: every name resolves to vault 1.
// noteSyncTestVaults 是只有一个仓库的 VaultService 替身：任何名称都解析为仓库 1。
type noteSyncTestVaults struct{ service.VaultService }

func (*noteSyncTestVaults) GetByName(context.Context, int64, string) (*domain.Vault, error) {
	return &domain.Vault{ID: 1, Name: "A"}, nil
}
func (*noteSyncTestVaults) GetOrCreate(context.Context, int64, string) (*domain.Vault, error) {
	return &domain.Vault{ID: 1, Name: "A"}, nil
}
func (*noteSyncTestVaults) MustGetID(context.Context, int64, string) (int64, error) { return 1, nil }
func (*noteSyncTestVaults) UpdateNoteStats(context.Context, int64, int64, int64, int64) error {
	return nil
}

// TestNoteSync_PermanentlyDeletedNoteIsDeletedOnOfflineClientNotRecreated is the regression test for the
// recycle-bin-retention requirement "tombstones within the retention period still sync deletions": a client
// that was offline while its note was permanently deleted, and still holds the same path, same hash and an
// older mtime, must be told to delete it — never asked to upload it and never able to recreate it.
// TestNoteSync_PermanentlyDeletedNoteIsDeletedOnOfflineClientNotRecreated 是 recycle-bin-retention 规格
// 「保留期内的墓碑仍可同步删除」的回归测试：笔记被永久删除期间离线的客户端，若仍持有同路径、同 hash、
// mtime 较旧的文件，必须被告知删除——不会被要求上传，也不会把它重新建立。
func TestNoteSync_PermanentlyDeletedNoteIsDeletedOnOfflineClientNotRecreated(t *testing.T) {
	t.Chdir(t.TempDir()) // note and history content folders are relative to the working directory

	queue := false
	maxConns := 1
	d := dao.New(nil, context.Background(),
		dao.WithConfig(&config.DatabaseConfig{Type: "sqlite", Path: filepath.Join("db.sqlite3"), MaxOpenConns: &maxConns, EnableWriteQueue: &queue}),
		dao.WithLogger(zap.NewNop()),
		dao.WithBleveManager(dao.NewBleveManager(util.Ptr(false), nil, zap.NewNop())),
	)
	t.Cleanup(func() {
		for _, key := range []string{"user_1", "user_note_history_1"} {
			if db := d.ResolveDB(key); db != nil {
				if sqlDB, err := db.DB(); err == nil {
					_ = sqlDB.Close()
				}
			}
		}
	})

	noteRepo := dao.NewNoteRepository(d)
	historyRepo := dao.NewNoteHistoryRepository(d)
	noteSvc := service.NewNoteService(nil, noteRepo, nil, nil, nil, historyRepo, &noteSyncTestVaults{}, nil, nil, nil, nil, nil)

	// --- Server state: a note that was deleted and then permanently deleted through the real service path
	// 服务端状态：笔记被删除，再经由真实服务路径永久删除
	const path = "doc.md"
	pathHash := util.EncodeHash32(path)
	ctx := context.Background()
	created, err := noteRepo.Create(ctx, &domain.Note{
		VaultID: 1, Path: path, PathHash: pathHash, Content: "hello", ContentHash: "same-hash",
		Action: domain.NoteActionCreate, Mtime: 5000, Ctime: 5000,
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.ResolveDB("user_1").Model(&model.Note{}).Where("id = ?", created.ID).
		Updates(map[string]any{"action": string(domain.NoteActionDelete), "rename": 0}).Error; err != nil {
		t.Fatal(err)
	}
	if err = noteSvc.RecycleClear(ctx, 1, &dto.NoteRecycleClearRequest{Vault: "A", Path: path}); err != nil {
		t.Fatal(err)
	}

	// --- Wire: an authenticated client that last synced an hour ago and still has the old file
	// 连线：一小时前最后同步过、仍持有旧文件的已认证客户端
	a := app.NewTestApp(&app.Services{NoteService: noteSvc, VaultService: &noteSyncTestVaults{}})
	h := NewNoteWSHandler(a)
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
	server.Use("NoteSync", h.NoteSync)
	server.Use("NoteSyncPageAck", h.NoteSyncPageAck)
	router := gin.New()
	router.GET("/ws", server.Run())
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)

	events := &sysTestEvents{frames: make(chan []byte, 16)}
	conn, _, err := gws.NewClient(events, &gws.ClientOption{Addr: strings.Replace(httpServer.URL, "http://", "ws://", 1) + "/ws?client=obsidian&lang=en"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.NetConn().Close() })
	go conn.ReadLoop()
	token, err := pkgapp.NewTokenManager(pkgapp.TokenConfig{SecretKey: host.GetAuthTokenKey(), Expiry: time.Hour}).Generate(1, "test", "", 1, "|")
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

	lastTime := time.Now().Add(-time.Hour).UnixMilli()
	end := client.request("NoteSync", map[string]any{
		"context":  "c1",
		"vault":    "A",
		"lastTime": lastTime,
		"notes": []map[string]any{
			{"path": path, "pathHash": pathHash, "contentHash": "same-hash", "mtime": 1000, "ctime": 1000},
		},
	})

	data, _ := end["data"].(map[string]any)
	if end["status"] != true || data == nil {
		t.Fatalf("NoteSync failed: %v", end)
	}
	// The server answers with a deletion only: nothing to upload, nothing to create on the client
	// 服务端只回应删除：没有要上传的，也没有要在客户端建立的
	if data["needDeleteCount"] != float64(1) || data["needUploadCount"] != float64(0) || data["needModifyCount"] != float64(0) {
		t.Fatalf("expected exactly one delete and no upload/modify, got %v", data)
	}

	// Pull the first page: it must carry the NoteSyncDelete for this path
	// 拉取第一页：必须带有这个路径的 NoteSyncDelete
	raw, _ := json.Marshal(map[string]any{"context": "c1", "vault": "A", "pageIndex": -1})
	if err = conn.WriteMessage(gws.OpcodeText, append([]byte("NoteSyncPageAck|"), raw...)); err != nil {
		t.Fatal(err)
	}
	deleted := false
	for i := 0; i < 4 && !deleted; i++ {
		frame := string(client.next())
		if strings.HasPrefix(frame, "NoteSyncDelete|") && strings.Contains(frame, pathHash) {
			deleted = true
		}
	}
	if !deleted {
		t.Fatal("expected a NoteSyncDelete message for the permanently deleted note")
	}

	// And the server never recreated it: still only the tombstone, no live note for this path
	// 服务端也没有把它重新建立：仍然只有墓碑，这个路径没有存活的笔记
	_, err = noteRepo.GetByPathHash(ctx, pathHash, 1, 1)
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("expected no live note for the path, got err=%v", err)
	}
	row, err := noteRepo.GetAllByPathHash(ctx, pathHash, 1, 1)
	if err != nil || row.Action != domain.NoteActionDelete || row.Rename != 2 {
		t.Fatalf("expected the Rename=2 tombstone to remain, got %+v err=%v", row, err)
	}
}
