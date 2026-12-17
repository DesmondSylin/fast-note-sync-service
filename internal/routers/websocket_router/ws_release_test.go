package websocket_router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/testutil/syncfixture"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/lxzan/gws"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type releaseWire struct {
	*syncfixture.Fixture
	server       *pkgapp.WebsocketServer
	sender, peer *sysWireClient
}

func newReleaseWire(t *testing.T) *releaseWire {
	t.Helper()
	db := syncfixture.New(t)
	h := NewNoteWSHandler(db.App)
	file := NewFileWSHandler(db.App)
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
	server.Use("NoteModify", h.NoteModify)
	server.Use("NoteDelete", h.NoteDelete)
	server.Use("FileDelete", file.FileDelete)
	server.Use("FileUploadCheck", file.FileUploadCheck)
	server.UseBinary("00", file.FileUploadChunkBinary)
	server.Use("FolderSync", NewFolderWSHandler(db.App).FolderSync)
	server.Use("NoteSync", h.NoteSync)
	server.Use("NoteSyncPageAck", h.NoteSyncPageAck)
	router := gin.New()
	router.GET("/ws", server.Run())
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)

	connect := func() *sysWireClient {
		events := &sysTestEvents{frames: make(chan []byte, 512)}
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

		return client
	}
	return &releaseWire{db, server, connect(), connect()}
}

func sendRelease(c *sysWireClient, action string, payload any) {
	c.t.Helper()
	raw, err := json.Marshal(payload)
	require.NoError(c.t, err)
	require.NoError(c.t, c.conn.WriteMessage(gws.OpcodeText, append([]byte(action+"|"), raw...)))
}

func expectRelease(c *sysWireClient, action, ctx, path string) map[string]any {
	c.t.Helper()
	frame := string(c.next())
	got, raw, _ := strings.Cut(frame, "|")
	require.Equal(c.t, action, got, frame)
	var res map[string]any
	require.NoError(c.t, json.Unmarshal([]byte(raw), &res))
	require.Equal(c.t, true, res["status"], frame)
	require.Equal(c.t, "T", res["vault"])
	if ctx != "" {
		require.Equal(c.t, ctx, res["context"])
	}
	data := res["data"].(map[string]any)
	if path != "" {
		require.Equal(c.t, path, data["path"])
	}
	return data
}

func releaseUpload(path, ctx, content string, mtime, ctime int64) map[string]any {
	return map[string]any{"vault": "T", "context": ctx, "path": path, "pathHash": util.EncodeHash32(path), "content": content, "contentHash": util.EncodeHash32(content), "size": len(content), "mtime": mtime, "ctime": ctime}
}

func (w *releaseWire) seedNote(t *testing.T, path, content string, action domain.NoteAction) {
	t.Helper()
	_, err := w.Notes.Create(t.Context(), &domain.Note{VaultID: 1, Path: path, PathHash: util.EncodeHash32(path), Content: content, ContentHash: util.EncodeHash32(content), Action: action, Mtime: 2000, Ctime: 1000}, 1)
	require.NoError(t, err)
}

func (w *releaseWire) seedDeleted(t *testing.T) {
	w.seedNote(t, "a.md", "V1", domain.NoteActionDelete)
	_, err := w.Files.Create(t.Context(), &domain.File{VaultID: 1, Path: "b.png", PathHash: util.EncodeHash32("b.png"), ContentHash: util.EncodeHash32("V1"), Size: 2, Action: domain.FileActionDelete, Mtime: 2000, Ctime: 1000}, 1)
	require.NoError(t, err)
}

func (w *releaseWire) records(t *testing.T) (*domain.Note, *domain.File) {
	t.Helper()
	n, err := w.Notes.GetAllByPathHash(t.Context(), util.EncodeHash32("a.md"), 1, 1)
	require.NoError(t, err)
	f, err := w.Files.GetByPathHash(t.Context(), util.EncodeHash32("b.png"), 1, 1)
	require.NoError(t, err)
	return n, f
}

func (w *releaseWire) uploadFile(t *testing.T, ctx string, mtime, ctime int64) *FileUploadBinaryChunkSession {
	t.Helper()
	sendRelease(w.sender, "FileUploadCheck", releaseUpload("b.png", ctx, "V2", mtime, ctime))
	data := expectRelease(w.sender, "FileUpload", ctx, "b.png")
	id := data["sessionId"].(string)
	session := w.server.GetSession("1", id).(*FileUploadBinaryChunkSession)
	frame := append([]byte("00"+id), 0, 0, 0, 0, 'V', '2')
	require.NoError(t, w.sender.conn.WriteMessage(gws.OpcodeBinary, frame))
	return session
}

func TestReleaseStaleRevive(t *testing.T) {
	w := newReleaseWire(t)
	w.seedDeleted(t)
	n, f := w.records(t)
	require.True(t, n.IsDeleted() && f.IsDeleted())
	for action, path := range map[string]string{"NoteModify": "a.md", "FileUploadCheck": "b.png"} {
		for _, key := range []string{"mtime", "ctime"} {
			payload := releaseUpload(path, key, "V2", 1000, 1000)
			payload[key] = 0
			response := w.sender.request(action, payload)
			require.EqualValues(t, code.ErrorInvalidParams.Code(), response["code"])
		}
	}
	// Comparing full rows includes the updated_timestamp watermark.
	n1, f1 := w.records(t)
	require.Equal(t, n, n1)
	require.Equal(t, f, f1)
	const tolerance = 300000
	nb, fb := n.UpdatedTimestamp-tolerance, f.UpdatedTimestamp-tolerance
	sendRelease(w.sender, "NoteModify", releaseUpload("a.md", "n1", "V2", nb-1, nb-2))
	expectRelease(w.sender, "NoteModifyAck", "n1", "a.md")
	expectRelease(w.sender, "NoteSyncDelete", "n1", "a.md")
	session := w.uploadFile(t, "f1", fb-2, fb-1)
	expectRelease(w.sender, "FileUploadAck", "f1", "b.png")
	expectRelease(w.sender, "FileSyncDelete", "f1", "b.png")
	require.Eventually(t, func() bool {
		_, err := os.Stat(session.SavePath)
		return w.server.GetSession("1", session.ID) == nil && os.IsNotExist(err)
	}, time.Second, time.Millisecond)
	require.NoFileExists(t, session.SavePath)
	n1, f1 = w.records(t)
	require.Equal(t, n, n1)
	require.Equal(t, f, f1)
	// A response on the same peer connection must be its first frame.
	sendRelease(w.peer, "NoteSyncPageAck", map[string]any{"vault": "T", "context": "peer-barrier", "pageIndex": 0})
	expectRelease(w.peer, "NoteSyncEnd", "peer-barrier", "")
	sendRelease(w.sender, "NoteModify", releaseUpload("a.md", "n2", "fresh", nb-2, nb))
	expectRelease(w.sender, "NoteModifyAck", "n2", "a.md")
	require.Equal(t, "fresh", expectRelease(w.peer, "NoteSyncModify", "", "a.md")["content"])
	w.uploadFile(t, "f2", fb, fb-2)
	expectRelease(w.sender, "FileUploadAck", "f2", "b.png")
	require.Equal(t, util.EncodeHash32("V2"), expectRelease(w.peer, "FileSyncUpdate", "", "b.png")["contentHash"])
	n1, f1 = w.records(t)
	require.False(t, n1.IsDeleted() || f1.IsDeleted())
}

func TestReleasePermanentTombstone(t *testing.T) {
	w := newReleaseWire(t)
	w.seedDeleted(t)
	before, _ := w.records(t)
	require.Eventually(t, func() bool { return time.Now().UnixMilli() > before.UpdatedTimestamp }, time.Second, time.Millisecond)
	require.NoError(t, w.App.NoteService.RecycleClear(t.Context(), 1, &dto.NoteRecycleClearRequest{Vault: "T", Path: "a.md"}))
	n, _ := w.records(t)
	require.EqualValues(t, 2, n.Rename)
	require.Greater(t, n.UpdatedTimestamp, before.UpdatedTimestamp)
	sendRelease(w.sender, "NoteModify", releaseUpload("a.md", "permanent", "old", n.UpdatedTimestamp-300001, n.UpdatedTimestamp-300002))
	expectRelease(w.sender, "NoteModifyAck", "permanent", "a.md")
	expectRelease(w.sender, "NoteSyncDelete", "permanent", "a.md")
	after, _ := w.records(t)
	require.Equal(t, n, after)
}

func TestReleaseFolderSync(t *testing.T) {
	w := newReleaseWire(t)
	old, err := w.Folders.Create(t.Context(), &domain.Folder{VaultID: 1, Path: "old", PathHash: util.EncodeHash32("old"), Action: domain.FolderActionDelete}, 1)
	require.NoError(t, err)
	sendRelease(w.sender, "FolderSync", map[string]any{"context": "folders", "vault": "T", "lastTime": old.UpdatedTimestamp + 1, "folders": []any{releaseUpload("old", "", "", 1000, 1000), releaseUpload("new", "", "", 1000, 1000)}})
	expectRelease(w.sender, "FolderSyncEnd", "folders", "")
	expectRelease(w.peer, "FolderSyncModify", "folders", "new")
	for _, path := range []string{"old", "new"} {
		item, err := w.Folders.GetByPathHash(t.Context(), util.EncodeHash32(path), 1, 1)
		require.NoError(t, err)
		require.Equal(t, path == "old", item.IsDeleted())
	}
}

func TestReleaseModifyCorrelation(t *testing.T) {
	w := newReleaseWire(t)
	for _, path := range []string{"a.md", "b.md", "equal.md", "later.md"} {
		w.seedNote(t, path, "V1", domain.NoteActionCreate)
	}
	sendRelease(w.sender, "NoteModify", releaseUpload("a.md", "n1", "V2", 2001, 1000))
	sendRelease(w.sender, "NoteModify", releaseUpload("b.md", "n2", "V1", 1999, 1000))
	pending := map[string]string{"n1": "a.md", "n2": "b.md"}
	for range 2 {
		action, body, ok := strings.Cut(string(w.sender.next()), "|")
		require.True(t, ok)
		var res struct {
			Vault, Context string
			Status         bool
			Data           struct {
				Path  string
				Mtime int64
			}
		}
		require.NoError(t, json.Unmarshal([]byte(body), &res))
		require.True(t, res.Status)
		require.Equal(t, "T", res.Vault)
		require.Contains(t, pending, res.Context)
		require.Equal(t, pending[res.Context], res.Data.Path)
		if res.Context == "n1" {
			require.Equal(t, "NoteModifyAck", action)
		} else {
			require.Equal(t, "NoteSyncMtime", action)
			require.EqualValues(t, 2000, res.Data.Mtime)
		}
		delete(pending, res.Context)
	}
	require.Empty(t, pending)
	require.Equal(t, "V2", expectRelease(w.peer, "NoteSyncModify", "", "a.md")["content"])
	for ctx, mtime := range map[string]int64{"equal": 2000, "later": 2001} {
		path := ctx + ".md"
		sendRelease(w.sender, "NoteModify", releaseUpload(path, ctx, "V1", mtime, 1000))
		expectRelease(w.sender, "NoteModifyAck", ctx, path)
	}
}

func TestReleaseIdempotentDelete(t *testing.T) {
	w := newReleaseWire(t)
	w.seedDeleted(t)
	n, f := w.records(t)
	for _, tc := range []struct{ action, path, ctx string }{
		{"NoteDelete", "a.md", "d1"}, {"FileDelete", "b.png", "d2"},
		{"NoteDelete", "missing.md", "d3"}, {"FileDelete", "missing.png", "d4"},
	} {
		sendRelease(w.sender, tc.action, map[string]any{"vault": "T", "context": tc.ctx, "path": tc.path, "pathHash": util.EncodeHash32(tc.path)})
		expectRelease(w.sender, tc.action+"Ack", tc.ctx, tc.path)
	}
	afterN, afterF := w.records(t)
	require.Equal(t, n, afterN)
	require.Equal(t, f, afterF)
	_, err := w.Notes.GetAllByPathHash(t.Context(), util.EncodeHash32("missing.md"), 1, 1)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	_, err = w.Files.GetByPathHash(t.Context(), util.EncodeHash32("missing.png"), 1, 1)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestReleaseNotePagination(t *testing.T) {
	w := newReleaseWire(t)
	w.App.Config().App.SyncDownChunkNum = 100
	want := map[string]string{}
	for i := 1; i <= 300; i++ {
		path := fmt.Sprintf("%03d.md", i)
		content := "fixture-" + path
		w.seedNote(t, path, content, domain.NoteActionCreate)
		want[path] = util.EncodeHash32(content)
	}
	begin := func(ctx string) {
		t.Helper()
		sendRelease(w.sender, "NoteSync", map[string]any{"vault": "T", "context": ctx, "lastTime": 0, "notes": []any{}})
		end := expectRelease(w.sender, "NoteSyncEnd", ctx, "")
		require.EqualValues(t, 300, end["needModifyCount"])
		t.Cleanup(func() { syncDownloadDelete(ctx, "note") })
	}
	ack := func(ctx string, page int) {
		sendRelease(w.sender, "NoteSyncPageAck", map[string]any{"context": ctx, "vault": "T", "pageIndex": page})
	}
	readPage := func(ctx string, page int, got map[string]string) {
		t.Helper()
		ack(ctx, page-1)
		meta := expectRelease(w.sender, "NoteSyncPage", ctx, "")
		require.EqualValues(t, page, meta["pageIndex"])
		require.EqualValues(t, 100, meta["totalCount"])
		require.Equal(t, page == 2, meta["isLast"])
		for range 100 {
			item := expectRelease(w.sender, "NoteSyncModify", ctx, "")
			path := item["path"].(string)
			require.NotContains(t, got, path)
			got[path] = item["contentHash"].(string)
		}
	}
	begin("slow")
	got := map[string]string{}
	readPage("slow", 0, got)
	entry, ok := syncDownloadGet("slow", "note")
	require.True(t, ok)
	entry.mu.Lock()
	expiry := entry.UpdatedAt.Add(syncDownloadCacheTTL + time.Second)
	entry.mu.Unlock()
	evictExpiredSyncDownloads(expiry)
	readPage("slow", 1, got)
	readPage("slow", 2, got)
	require.Equal(t, want, got)

	begin("lost")
	readPage("lost", 0, map[string]string{})
	syncDownloadDelete("lost", "note")
	ack("lost", 0)
	end := expectRelease(w.sender, "NoteSyncEnd", "lost", "")
	for _, key := range []string{"lastTime", "needModifyCount", "needDeleteCount", "needUploadCount", "needSyncMtimeCount"} {
		require.EqualValues(t, 0, end[key], key)
	}
}
