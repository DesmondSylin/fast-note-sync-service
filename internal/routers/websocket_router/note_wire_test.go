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
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/diff"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/lxzan/gws"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type wireFolders struct{ service.FolderService }

func (wireFolders) SyncResourceFID(context.Context, int64, int64, []int64, []int64) error { return nil }

type racingNotes struct {
	queries int
	service.NoteService
	repo    domain.NoteRepository
	races   []string
	refresh string
	files   int
	service.ConflictService
}

func (r *racingNotes) WithClient(string, string, string) service.NoteService { return r }
func (r *racingNotes) CreateConflictFile(context.Context, int64, *dto.ConflictFileRequest) (*dto.ConflictFileResponse, error) {
	r.files++
	return &dto.ConflictFileResponse{}, nil
}
func (r *racingNotes) UpdateCheckWithNote(ctx context.Context, u int64, p *dto.NoteUpdateCheckRequest) (string, *domain.Note, *dto.NoteDTO, error) {
	if p.ContentHash == "" && r.refresh == "error" {
		return "", nil, nil, errors.New("read failed")
	}
	m, n, d, e := r.NoteService.UpdateCheckWithNote(ctx, u, p)
	if p.ContentHash == "" && r.refresh == "delete" {
		n.Action = domain.NoteActionDelete
	}
	return m, n, d, e
}
func (r *racingNotes) ModifyOrCreate(ctx context.Context, u int64, p *dto.NoteModifyOrCreateRequest, b bool, n ...*domain.Note) (bool, *dto.NoteDTO, error) {
	if len(r.races) > 0 {
		other := *n[0]
		other.Content = r.races[0]
		r.races = r.races[1:]
		other.ContentHash = util.EncodeHash32(other.Content)
		other.Version++
		if _, e := r.repo.Update(ctx, &other, u); e != nil {
			return false, nil, e
		}
	}
	return r.NoteService.ModifyOrCreate(ctx, u, p, b, n...)
}

type noteWire struct {
	a, b, c    *sysWireClient
	svc        *racingNotes
	history    domain.NoteHistoryRepository
	logs       *observer.ObservedLogs
	register   bool
	registered chan bool
}

func setupNoteWire(t *testing.T, strategy string) *noteWire {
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
	noteSvc := service.NewNoteService(nil, noteRepo, nil, nil, nil, historyRepo, &noteSyncTestVaults{}, wireFolders{}, nil, nil, nil, nil)

	r := &racingNotes{NoteService: noteSvc, repo: noteRepo}
	w := &noteWire{svc: r, history: historyRepo, registered: make(chan bool, 1)}
	history := service.NewNoteHistoryService(historyRepo, noteRepo, nil, &noteSyncTestVaults{}, wireFolders{}, noteSvc, nil, nil, zap.NewNop(), nil)
	a := app.NewTestApp(&app.Services{NoteService: r, NoteHistoryService: history, ConflictService: r, VaultService: &noteSyncTestVaults{}})
	core, logs := observer.New(zap.InfoLevel)
	w.logs = logs
	*a.Logger() = *zap.New(core)
	h := NewNoteWSHandler(a)
	host := &noteHost{}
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
	server.Use("NoteModify", func(c *pkgapp.WebsocketClient, m *pkgapp.WebSocketMessage) {
		if w.register {
			c.DiffMergePaths["a.md"] = pkgapp.DiffMergeEntry{}
		}
		h.NoteModify(c, m)
	})
	server.Use("NoteSync", func(c *pkgapp.WebsocketClient, m *pkgapp.WebSocketMessage) {
		h.NoteSync(c, m)
		_, ok := c.DiffMergePaths["a.md"]
		w.registered <- ok
	})
	server.Use("NoteSyncPageAck", h.NoteSyncPageAck)
	router := gin.New()
	router.GET("/ws", server.Run())
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)

	connect := func(name string) *sysWireClient {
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

		require.Equal(t, true, client.request("ClientInfo", map[string]any{"name": name, "type": "desktop", "version": "1", "offlineSyncStrategy": strategy})["status"])
		return client
	}
	w.a, w.b, w.c = connect("A"), connect("B"), connect("C")
	return w
}
func readNoteFrame(t *testing.T, c *sysWireClient, action string) map[string]any {
	t.Helper()
	raw := string(c.next())
	require.True(t, strings.HasPrefix(raw, action+"|"), raw)
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(strings.SplitN(raw, "|", 2)[1]), &data))
	return data
}
func (w *noteWire) quiet(t *testing.T) {
	t.Helper()
	for _, c := range []*sysWireClient{w.a, w.b, w.c} {
		select {
		case msg := <-c.events.frames:
			t.Fatalf("unexpected %s", msg)
		case <-time.After(4 * time.Millisecond):
		}
	}
}
func TestNoteWriteWire(t *testing.T) {
	for _, strategy := range []string{"", "newTimeMerge", "ignoreTimeMerge", "manualMerge"} {
		cases := []string{"reject", "accept", "hit", "undo", "createEdit", "resolved", "diverge", "missing", "oldDiverge", "oldMissing", "oldReject"}
		if strategy == "" {
			cases = append(cases, "delete", "error", "history", "snapshot", "early", "late", "conflict", "race", "exhaust", "changed", "tombstone")
		}
		if strategy == "manualMerge" {
			cases = append(cases, "oldChanged")
		}
		if strategy == "newTimeMerge" || strategy == "ignoreTimeMerge" {
			cases = append(cases, "history", "retryMerge")
		}
		for _, kind := range cases {
			t.Run(strategy+"/"+kind, func(t *testing.T) {
				w := setupNoteWire(t, strategy)
				ctx := context.Background()
				hash := util.EncodeHash32
				path := hash("a.md")
				base, local, server := "one", "two", "three"
				outcome := "write"
				mtime := int64(6000)
				var sent []string
				switch kind {
				case "reject", "oldReject", "delete", "error":
					local = base
					outcome = "reject"
					w.svc.refresh = kind
				case "accept", "resolved":
					server = base
				case "undo":
					local = base
					sent = []string{hash(server)}
				case "createEdit", "hit":
					sent = []string{hash(server)}
				case "history", "snapshot":
					w.register = strategy != ""
					base = "one\nmiddle\nlast"
					local = "first\nmiddle\nlast"
					server = "one\nmiddle\nend"
					outcome = "merge"
				case "early", "late":
					base = "one"
					local = base + "\ntwo"
					server = base + "\nthree"
					outcome = "merge"
					if kind == "early" {
						mtime = 4000
					}
				case "conflict":
					outcome = "conflict"
				case "race", "exhaust", "retryMerge":
					w.svc.races = []string{"other"}
					outcome = "conflict"
					if kind == "race" {
						server = base
					}
					if kind == "exhaust" {
						w.svc.races = []string{"other", "next", "last"}
						sent = []string{hash(server), hash("other"), hash("next")}
						outcome = "error"
					}
					if kind == "retryMerge" {
						w.register = true
						outcome = "forced"
					}
				case "changed", "oldChanged":
					sent = []string{hash(server)}
					outcome = "conflict"
				case "tombstone":
					outcome = "deleted"
				default:
					if strategy == "manualMerge" || strategy == "" && !strings.HasPrefix(kind, "old") {
						outcome = "conflict"
					}
				}
				action := domain.NoteActionCreate
				if kind == "tombstone" {
					action = domain.NoteActionDelete
				}
				n, e := w.svc.repo.Create(ctx, &domain.Note{VaultID: 1, Path: "a.md", PathHash: path, Content: server, ContentHash: hash(server), Action: action, Mtime: 5000, Ctime: 1000, Version: 1}, 1)
				require.NoError(t, e)
				if kind == "snapshot" {
					require.NoError(t, w.svc.repo.UpdateSnapshot(ctx, base, hash(base), 1, n.ID, 1))
				}
				if kind == "history" || kind == "early" || kind == "late" || kind == "conflict" {
					_, e = w.history.Create(ctx, &domain.NoteHistory{NoteID: n.ID, VaultID: 1, Content: base, ContentHash: hash(base), Version: 1}, 1)
					require.NoError(t, e)
				}
				count := func() int64 {
					_, total, e := w.history.ListByNoteID(ctx, n.ID, 1, 20, 1)
					require.NoError(t, e)
					return total
				}
				before := count()
				missing := kind == "missing" || kind == "oldMissing" || kind == "createEdit"
				req := dto.NoteModifyOrCreateRequest{Vault: "A", Context: "k", Path: n.Path, PathHash: path, Content: local, ContentHash: hash(local), BaseHash: hash(base), BaseHashMissing: missing, Mtime: mtime, Ctime: 1000, SentHashesSupported: !strings.HasPrefix(kind, "old"), SentHashes: sent, IsConflictResolved: kind == "resolved" || strings.HasSuffix(kind, "Changed") || kind == "changed"}
				if missing {
					req.BaseHash = ""
				}
				start := time.Now().UnixMilli()
				raw, _ := json.Marshal(req)
				require.NoError(t, w.c.conn.WriteMessage(gws.OpcodeText, append([]byte("NoteModify|"), raw...)))
				if kind == "error" {
					outcome = "error"
				}
				if outcome == "forced" {
					require.EqualValues(t, 530, readNoteFrame(t, w.c, NoteSyncNeedPush)["code"])
					require.Equal(t, 1, w.svc.files)
				}
				expected := server
				version := n.Version
				if kind == "race" || kind == "retryMerge" {
					expected = "other"
					version++
				}
				if kind == "exhaust" {
					expected = "last"
					version += 3
				}
				switch outcome {
				case "conflict":
					f := readNoteFrame(t, w.c, NoteSyncNeedPush)
					require.EqualValues(t, 530, f["code"])
					d := f["data"].(map[string]any)
					require.Equal(t, expected, d["serverContent"])
					require.Equal(t, hash(expected), d["serverHash"])
					if kind == "conflict" {
						require.Equal(t, base, d["baseContent"])
					} else if strategy == "" {
						require.Nil(t, d["baseContent"])
					}
				case "error":
					f := readNoteFrame(t, w.c, NoteModifyAck)
					require.Equal(t, false, f["status"])
					require.Equal(t, n.Path, f["path"])
					require.Equal(t, n.Path, f["data"].(map[string]any)["path"])
				default:
					f := readNoteFrame(t, w.c, NoteModifyAck)
					require.Equal(t, "k", f["context"])
					require.Equal(t, true, f["status"])
					d := f["data"].(map[string]any)
					require.Equal(t, hash(local), d["contentHash"])
					if outcome == "reject" || outcome == "merge" || outcome == "forced" || outcome == "deleted" {
						require.EqualValues(t, 0, d["lastTime"])
					}
					if outcome == "reject" {
						require.Equal(t, true, d["rejected"])
					}
					if kind == "delete" || kind == "tombstone" {
						require.Equal(t, "k", readNoteFrame(t, w.c, NoteSyncDelete)["context"])
						break
					}
					if outcome == "merge" {
						m, e := diff.MergeTexts(base, local, server, mtime <= 5000)
						require.NoError(t, e)
						require.False(t, m.HasConflict)
						expected = m.Content
					}
					if outcome == "write" {
						expected = local
					}
					if outcome == "forced" {
						expected, e = diff.MergeTextsIgnoreConflictIgnoreDelete("other", local, "other", strategy == "ignoreTimeMerge")
						require.NoError(t, e)
					}
					clients := []*sysWireClient{}
					if outcome != "reject" {
						version++
						clients = append(clients, w.a, w.b)
					}
					if outcome != "write" {
						clients = append(clients, w.c)
					}
					for _, client := range clients {
						msg := readNoteFrame(t, client, NoteSyncModify)
						require.Equal(t, "A", msg["vault"])
						if client == w.c {
							require.Equal(t, "k", msg["context"])
						} else {
							require.Empty(t, msg["context"])
						}
						data := msg["data"].(map[string]any)
						require.Equal(t, expected, data["content"])
						require.Equal(t, hash(expected), data["contentHash"])
					}
				}
				got, e := w.svc.repo.GetAllByPathHash(ctx, path, 1, 1)
				require.NoError(t, e)
				require.Equal(t, expected, got.Content)
				require.Equal(t, hash(expected), got.ContentHash)
				require.Equal(t, version, got.Version)
				require.Equal(t, before, count())
				if version == n.Version {
					require.Equal(t, n.UpdatedTimestamp, got.UpdatedTimestamp)
				} else {
					require.GreaterOrEqual(t, got.UpdatedTimestamp, start)
				}
				if outcome == "merge" {
					require.GreaterOrEqual(t, got.Mtime, start)
					require.LessOrEqual(t, got.Mtime, time.Now().UnixMilli())
				}
				for reason, need := range map[string]bool{"reject stale note": outcome == "reject", "retry changed note": kind == "race" || kind == "exhaust" || kind == "retryMerge", "note conflict": outcome == "conflict" || outcome == "forced"} {
					if !need {
						continue
					}
					entries := w.logs.FilterMessage(reason).All()
					require.NotEmpty(t, entries)
					fields := entries[0].ContextMap()
					for _, key := range []string{"traceId", "uid", "path", "context", "vault", "clientName", "clientType", "clientVersion", "baseHash", "serverHash", "contentHash", "offlineSyncStrategy", "entry"} {
						require.Contains(t, fields, key)
					}
					require.Equal(t, "NoteModify", fields["entry"])
				}
				w.quiet(t)
			})
		}
	}
}

type noteHost struct{ sysTestHost }

func (*noteHost) CheckVersion(string) pkgapp.CheckVersionInfo { return pkgapp.CheckVersionInfo{} }

func (r *racingNotes) ListMetaByPathHashes(ctx context.Context, u int64, v string, keys []string) (map[string]*dto.NoteDTO, error) {
	r.queries++
	if r.refresh == "fail" {
		return nil, errors.New("lookup failed")
	}
	return r.NoteService.ListMetaByPathHashes(ctx, u, v, keys)
}
func TestNoteSyncWriteDecision(t *testing.T) {
	for _, tc := range []struct {
		name, strategy, base string
		older, upload, miss  bool
	}{
		{"hit", "", "1", false, false, false}, {"manual", "manualMerge", "1", false, false, false}, {"miss", "", "1", false, false, true}, {"accept", "newTimeMerge", "3", true, true, false}, {"sent", "manualMerge", "1", true, true, true}, {"merge", "", "2", true, true, false}, {"missing", "", "", true, true, false}, {"old", "", "", true, false, false}, {"fail", "", "1", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := setupNoteWire(t, tc.strategy)
			w.svc.refresh = tc.name
			n, e := w.svc.repo.Create(context.Background(), &domain.Note{VaultID: 1, Path: "a.md", PathHash: "h", Content: "three", ContentHash: "3", Action: domain.NoteActionCreate, Mtime: 5000, Ctime: 1000}, 1)
			require.NoError(t, e)
			item := dto.NoteSyncCheckRequest{Path: n.Path, PathHash: "h", ContentHash: "1", BaseHash: tc.base, Mtime: 6000, Ctime: 1000}
			if tc.older {
				item.Mtime = 4000
			}
			if tc.name == "sent" {
				item.SentHashes = []string{"3"}
			}
			last := int64(1)
			queries := 0
			if tc.miss {
				last = n.UpdatedTimestamp + 1
				queries++
			}
			end := w.c.request("NoteSync", dto.NoteSyncRequest{Context: "k", Vault: "A", LastTime: last, SentHashesSupported: tc.name != "old", Notes: []dto.NoteSyncCheckRequest{item}})
			require.Equal(t, true, end["status"], end)
			require.Equal(t, tc.upload && tc.strategy != "", <-w.registered)
			require.Equal(t, queries, w.svc.queries)
			if tc.name == "fail" {
				require.Equal(t, 1, w.logs.FilterMessage("note metadata lookup failed; requesting upload").Len())
			}
			data := end["data"].(map[string]any)
			uploads := 0
			action := NoteSyncModify
			if tc.upload {
				uploads = 1
				action = NoteSyncNeedPush
			}
			require.EqualValues(t, uploads, data["needUploadCount"])
			require.EqualValues(t, 1-uploads, data["needModifyCount"])
			require.NoError(t, w.c.conn.WriteMessage(gws.OpcodeText, []byte(`NoteSyncPageAck|{"context":"k","vault":"A","pageIndex":-1}`)))
			readNoteFrame(t, w.c, NoteSyncPage)
			frame := readNoteFrame(t, w.c, action)
			d := frame["data"].(map[string]any)
			require.Equal(t, n.Path, d["path"])
			if !tc.upload {
				require.Equal(t, "three", d["content"])
			}
		})
	}
}
