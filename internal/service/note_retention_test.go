package service_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dao"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	domainmocks "github.com/haierkeys/fast-note-sync-service/internal/domain/mocks"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/model"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	servicemocks "github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const retentionUID = int64(1)

// retentionEnv wires the real note and history repositories (SQLite in a temp workspace) under a real
// noteService, so ordering, protection and tombstone behaviour are tested end to end.
// retentionEnv 以真实的笔记与历史 repository（临时工作区中的 SQLite）搭配真实的 noteService，
// 端到端测试顺序、保护与墓碑行为。
type retentionEnv struct {
	dao     *dao.Dao
	notes   domain.NoteRepository
	history domain.NoteHistoryRepository
	vault   *servicemocks.MockVaultService
	cutoff  int64 // retention cutoff (ms): anything older counts as expired // 保留期截止时间（毫秒）：更早的视为过期
}

func newRetentionEnv(t *testing.T) *retentionEnv {
	t.Helper()

	tempDir, err := os.MkdirTemp("", "fast-note-sync-service-retention-test-*")
	require.NoError(t, err)
	origWd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(tempDir))
	require.NoError(t, os.MkdirAll(filepath.Join("storage", "database"), 0755))

	maxConns := 1
	d := dao.New(nil, context.Background(),
		dao.WithConfig(&config.DatabaseConfig{
			Type:             "sqlite",
			Path:             filepath.Join("storage", "database", "db.sqlite3"),
			MaxOpenConns:     &maxConns,
			EnableWriteQueue: util.Ptr(false),
		}),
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
		_ = os.Chdir(origWd)
		_ = os.RemoveAll(tempDir)
	})

	vault := &servicemocks.MockVaultService{}
	vault.On("UpdateNoteStats", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()

	return &retentionEnv{
		dao:     d,
		notes:   dao.NewNoteRepository(d),
		history: dao.NewNoteHistoryRepository(d),
		vault:   vault,
		cutoff:  time.Now().Add(-90 * 24 * time.Hour).UnixMilli(),
	}
}

func (e *retentionEnv) service(history domain.NoteHistoryRepository) service.NoteService {
	userRepo := &domainmocks.MockUserRepository{}
	userRepo.On("GetAllUIDs", mock.Anything).Return([]int64{retentionUID}, nil)
	return service.NewNoteService(userRepo, e.notes, nil, nil, nil, history, e.vault, nil, nil, nil, nil, nil)
}

func (e *retentionEnv) expired() int64 { return e.cutoff - 24*time.Hour.Milliseconds() }

// seedNote creates a note with `versions` history versions and then forces its deletion state and
// UpdatedTimestamp (Create always stamps "now").
// seedNote 建立一篇带 `versions` 个历史版本的笔记，再强制设置删除状态与 UpdatedTimestamp（Create 一律设为「现在」）。
func (e *retentionEnv) seedNote(t *testing.T, vaultID int64, path string, action domain.NoteAction, rename, updatedTimestamp int64, versions int) int64 {
	t.Helper()
	ctx := context.Background()

	note, err := e.notes.Create(ctx, &domain.Note{
		VaultID:     vaultID,
		Path:        path,
		PathHash:    util.EncodeHash32(path),
		Content:     "content of " + path,
		ContentHash: "hash-" + path,
		Action:      domain.NoteActionCreate,
		Mtime:       1000,
		Ctime:       1000,
	}, retentionUID)
	require.NoError(t, err)

	require.NoError(t, e.dao.ResolveDB("user_1").WithContext(ctx).Model(&model.Note{}).Where("id = ?", note.ID).
		Updates(map[string]any{"action": string(action), "rename": rename, "updated_timestamp": updatedTimestamp}).Error)

	e.seedHistory(t, note.ID, versions)
	return note.ID
}

func (e *retentionEnv) seedHistory(t *testing.T, noteID int64, versions int) {
	t.Helper()
	for v := 1; v <= versions; v++ {
		_, err := e.history.Create(context.Background(), &domain.NoteHistory{
			NoteID: noteID, VaultID: 1, Path: "x.md", DiffPatch: "patch", Content: "old", ContentHash: "h",
			Version: int64(v), CreatedAt: time.Now(), UpdatedAt: time.Now(),
		}, retentionUID)
		require.NoError(t, err)
	}
}

func (e *retentionEnv) versions(t *testing.T, noteID int64) int64 {
	t.Helper()
	_, total, err := e.history.ListByNoteID(context.Background(), noteID, 1, 1, retentionUID)
	require.NoError(t, err)
	return total
}

// noteRow returns the raw row (any state) or nil when it was physically deleted.
// noteRow 返回原始资料列（任何状态）；已被物理删除则回传 nil。
func (e *retentionEnv) noteRow(t *testing.T, noteID int64) *model.Note {
	t.Helper()
	var m model.Note
	err := e.dao.ResolveDB("user_1").Where("id = ?", noteID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	require.NoError(t, err)
	return &m
}

func (e *retentionEnv) noteContentExists(noteID int64) bool {
	_, err := os.Stat(filepath.Join(e.dao.GetNoteFolderPath(retentionUID, noteID), "content.txt"))
	return err == nil
}

// failingHistoryRepo makes DeleteByNoteIDs fail while delegating everything else to the real repository.
// failingHistoryRepo 让 DeleteByNoteIDs 失败，其余委派给真实 repository。
type failingHistoryRepo struct {
	domain.NoteHistoryRepository
	calls int
}

func (f *failingHistoryRepo) DeleteByNoteIDs(ctx context.Context, noteIDs []int64, uid int64) error {
	f.calls++
	return errors.New("simulated history deletion failure")
}

// ---------------------------------------------------------------------------
// Periodic physical cleanup (D3 / D5)
// ---------------------------------------------------------------------------

func TestNoteRetention_CleanupByTime_ProtectKeepsRecycleBinNotes(t *testing.T) {
	env := newRetentionEnv(t)
	now := time.Now().UnixMilli()

	recycle := env.seedNote(t, 1, "recycle.md", domain.NoteActionDelete, 0, env.expired(), 3)
	renamed := env.seedNote(t, 1, "renamed.md", domain.NoteActionDelete, 1, env.expired(), 3)
	purged := env.seedNote(t, 1, "purged.md", domain.NoteActionDelete, 2, env.expired(), 3)
	fresh := env.seedNote(t, 1, "fresh.md", domain.NoteActionDelete, 1, now, 3)
	active := env.seedNote(t, 1, "active.md", domain.NoteActionModify, 0, env.expired(), 3)

	// History of a note whose record no longer exists (a pre-upgrade orphan)
	// 笔记纪录已不存在的历史（升级前留下的孤儿）
	const orphanNoteID = int64(9999)
	env.seedHistory(t, orphanNoteID, 4)

	require.NoError(t, env.service(env.history).CleanupByTime(context.Background(), env.cutoff, true))

	// Recycle bin note: kept together with its history and content
	// 回收桶笔记：连同历史与内容一起保留
	require.NotNil(t, env.noteRow(t, recycle))
	require.True(t, env.noteContentExists(recycle))
	require.Equal(t, int64(3), env.versions(t, recycle))

	// Tombstones: note, content and history are all gone
	// 墓碑：笔记、内容与历史全部删除
	for _, id := range []int64{renamed, purged} {
		require.Nil(t, env.noteRow(t, id), "tombstone %d should be physically deleted", id)
		require.False(t, env.noteContentExists(id))
		require.Equal(t, int64(0), env.versions(t, id))
	}

	// Unexpired and live notes keep everything
	// 未过期与未删除的笔记完整保留
	for _, id := range []int64{fresh, active} {
		require.NotNil(t, env.noteRow(t, id))
		require.Equal(t, int64(3), env.versions(t, id))
	}

	// The pre-upgrade orphan history is never touched
	// 升级前的孤儿历史不会被动到
	require.Equal(t, int64(4), env.versions(t, orphanNoteID))
}

func TestNoteRetention_CleanupByTime_WithoutProtectDeletesAllExpired(t *testing.T) {
	env := newRetentionEnv(t)
	now := time.Now().UnixMilli()

	recycle := env.seedNote(t, 1, "recycle.md", domain.NoteActionDelete, 0, env.expired(), 3)
	renamed := env.seedNote(t, 1, "renamed.md", domain.NoteActionDelete, 1, env.expired(), 3)
	purged := env.seedNote(t, 1, "purged.md", domain.NoteActionDelete, 2, env.expired(), 3)
	fresh := env.seedNote(t, 1, "fresh.md", domain.NoteActionDelete, 0, now, 3)
	const orphanNoteID = int64(9999)
	env.seedHistory(t, orphanNoteID, 4)

	require.NoError(t, env.service(env.history).CleanupByTime(context.Background(), env.cutoff, false))

	for _, id := range []int64{recycle, renamed, purged} {
		require.Nil(t, env.noteRow(t, id), "expired note %d should be physically deleted", id)
		require.False(t, env.noteContentExists(id))
		require.Equal(t, int64(0), env.versions(t, id), "its history must go with it")
	}
	require.NotNil(t, env.noteRow(t, fresh))
	require.Equal(t, int64(3), env.versions(t, fresh))
	require.Equal(t, int64(4), env.versions(t, orphanNoteID), "orphan history must stay")
}

func TestNoteRetention_CleanupByTime_HistoryFailureKeepsNotesAndRetries(t *testing.T) {
	env := newRetentionEnv(t)
	purged := env.seedNote(t, 1, "purged.md", domain.NoteActionDelete, 2, env.expired(), 3)

	failing := &failingHistoryRepo{NoteHistoryRepository: env.history}
	err := env.service(failing).CleanupByTime(context.Background(), env.cutoff, true)

	require.Error(t, err)
	require.Equal(t, 1, failing.calls)
	// Note record and content are untouched, so the next run can retry
	// 笔记纪录与内容原封不动，下一次执行即可重试
	require.NotNil(t, env.noteRow(t, purged))
	require.True(t, env.noteContentExists(purged))
	require.Equal(t, int64(3), env.versions(t, purged))

	require.NoError(t, env.service(env.history).CleanupByTime(context.Background(), env.cutoff, true))
	require.Nil(t, env.noteRow(t, purged))
	require.Equal(t, int64(0), env.versions(t, purged))
}

// ---------------------------------------------------------------------------
// Permanent delete (D4)
// ---------------------------------------------------------------------------

func (e *retentionEnv) recycleClear(t *testing.T, svc service.NoteService, vaultName, path string) error {
	t.Helper()
	e.vault.On("MustGetID", mock.Anything, retentionUID, "v1").Return(int64(1), nil).Maybe()
	e.vault.On("MustGetID", mock.Anything, retentionUID, "v2").Return(int64(2), nil).Maybe()
	return svc.RecycleClear(context.Background(), retentionUID, &dto.NoteRecycleClearRequest{Vault: vaultName, Path: path})
}

func TestNoteRetention_RecycleClear_SingleNoteDeletesHistoryAndLeavesTombstone(t *testing.T) {
	env := newRetentionEnv(t)
	id := env.seedNote(t, 1, "a.md", domain.NoteActionDelete, 0, env.expired(), 30)
	other := env.seedNote(t, 1, "b.md", domain.NoteActionDelete, 0, env.expired(), 5)
	before := env.noteRow(t, id).UpdatedTimestamp

	require.NoError(t, env.recycleClear(t, env.service(env.history), "v1", "a.md"))

	require.Equal(t, int64(0), env.versions(t, id), "all versions of the permanently deleted note are gone")
	require.Equal(t, int64(5), env.versions(t, other), "other recycle bin notes keep their history")

	// The note no longer shows up in the recycle bin lookup (what the list API relies on)
	// 笔记不再出现在回收桶查询中（列表 API 依赖的就是这个查询）
	_, err := env.notes.GetByPathHashIncludeRecycle(context.Background(), util.EncodeHash32("a.md"), 1, retentionUID, true)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	// The tombstone row stays (so the deletion still syncs) with a fresh timestamp
	// 墓碑列仍在（删除仍可同步），且时间戳已更新
	row := env.noteRow(t, id)
	require.NotNil(t, row)
	require.EqualValues(t, 2, row.Rename)
	require.Equal(t, string(domain.NoteActionDelete), row.Action)
	require.Greater(t, row.UpdatedTimestamp, before)
	require.True(t, env.noteContentExists(id), "content stays until the tombstone expires")

	// The other note is still in the recycle bin
	// 另一篇笔记仍在回收桶
	_, err = env.notes.GetByPathHashIncludeRecycle(context.Background(), util.EncodeHash32("b.md"), 1, retentionUID, true)
	require.NoError(t, err)
}

func TestNoteRetention_RecycleClear_ClearAllOnlyAffectsThatVaultsRecycleBin(t *testing.T) {
	env := newRetentionEnv(t)
	trash := []int64{
		env.seedNote(t, 1, "t1.md", domain.NoteActionDelete, 0, env.expired(), 4),
		env.seedNote(t, 1, "t2.md", domain.NoteActionDelete, 0, env.expired(), 4),
		env.seedNote(t, 1, "t3.md", domain.NoteActionDelete, 0, env.expired(), 4),
	}
	live := env.seedNote(t, 1, "live.md", domain.NoteActionModify, 0, env.expired(), 4)
	tombstone := env.seedNote(t, 1, "old.md", domain.NoteActionDelete, 1, env.expired(), 4)
	otherVault := env.seedNote(t, 2, "v2.md", domain.NoteActionDelete, 0, env.expired(), 4)

	require.NoError(t, env.recycleClear(t, env.service(env.history), "v1", ""))

	for _, id := range trash {
		require.Equal(t, int64(0), env.versions(t, id))
		require.EqualValues(t, 2, env.noteRow(t, id).Rename)
	}
	for _, id := range []int64{live, tombstone, otherVault} {
		require.Equal(t, int64(4), env.versions(t, id), "note %d must keep its history", id)
	}
	require.EqualValues(t, 1, env.noteRow(t, tombstone).Rename, "existing tombstones are not re-marked")
	require.EqualValues(t, 0, env.noteRow(t, otherVault).Rename, "other vault stays in its recycle bin")
}

func TestNoteRetention_RecycleClear_HistoryFailureKeepsNoteInRecycleBinAndRetrySucceeds(t *testing.T) {
	env := newRetentionEnv(t)
	id := env.seedNote(t, 1, "a.md", domain.NoteActionDelete, 0, env.expired(), 6)

	failing := &failingHistoryRepo{NoteHistoryRepository: env.history}
	err := env.recycleClear(t, env.service(failing), "v1", "a.md")

	require.Error(t, err)
	row := env.noteRow(t, id)
	require.EqualValues(t, 0, row.Rename, "note must stay in the recycle bin")
	_, lookupErr := env.notes.GetByPathHashIncludeRecycle(context.Background(), util.EncodeHash32("a.md"), 1, retentionUID, true)
	require.NoError(t, lookupErr)
	require.Equal(t, int64(6), env.versions(t, id))

	require.NoError(t, env.recycleClear(t, env.service(env.history), "v1", "a.md"))
	require.Equal(t, int64(0), env.versions(t, id))
	require.EqualValues(t, 2, env.noteRow(t, id).Rename)
}
