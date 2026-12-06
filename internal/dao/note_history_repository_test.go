package dao

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// historyTestEnv is a temporary workspace with a *Dao backed by SQLite (write queue disabled, so
// ExecuteWrite runs synchronously) and the history repository on top of it.
// historyTestEnv 是临时工作区：以 SQLite 为后端的 *Dao（关闭写队列，ExecuteWrite 同步执行）及其上的历史 repository。
type historyTestEnv struct {
	dao  *Dao
	repo domain.NoteHistoryRepository
}

func setupHistoryTestEnv(t *testing.T) *historyTestEnv {
	t.Helper()

	tempDir, err := os.MkdirTemp("", "fast-note-sync-service-history-test-*")
	require.NoError(t, err)
	origWd, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(tempDir))
	require.NoError(t, os.MkdirAll(filepath.Join("storage", "database"), 0755))

	dbPath := filepath.Join("storage", "database", "db.sqlite3")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)

	dbCfg := &config.DatabaseConfig{
		Type:             "sqlite",
		Path:             dbPath,
		EnableWriteQueue: util.Ptr(false),
	}
	d := New(db, context.Background(),
		WithConfig(dbCfg),
		WithUserDatabaseConfig(dbCfg),
		WithLogger(zap.NewNop()),
	)

	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		_ = os.Chdir(origWd)
		_ = os.RemoveAll(tempDir)
	})

	return &historyTestEnv{dao: d, repo: NewNoteHistoryRepository(d)}
}

// seedVersions creates versions 1..count for a note; versions at or below oldCount are created at
// `oldAt`, the rest at `recentAt`. It returns the history IDs indexed by version-1.
// seedVersions 为笔记建立版本 1..count；版本号 <= oldCount 的建立时间为 oldAt，其余为 recentAt。返回以 version-1 为索引的历史 ID。
func (e *historyTestEnv) seedVersions(t *testing.T, noteID, uid int64, count, oldCount int, oldAt, recentAt time.Time) []int64 {
	t.Helper()
	ids := make([]int64, 0, count)
	for v := 1; v <= count; v++ {
		at := recentAt
		if v <= oldCount {
			at = oldAt
		}
		h, err := e.repo.Create(context.Background(), &domain.NoteHistory{
			NoteID:      noteID,
			VaultID:     1,
			Path:        "a.md",
			DiffPatch:   "patch",
			Content:     "content",
			ContentHash: "hash",
			Version:     int64(v),
			CreatedAt:   at,
			UpdatedAt:   at,
		}, uid)
		require.NoError(t, err)
		ids = append(ids, h.ID)
	}
	return ids
}

func (e *historyTestEnv) versionCount(t *testing.T, noteID, uid int64) int64 {
	t.Helper()
	_, total, err := e.repo.ListByNoteID(context.Background(), noteID, 1, 1, uid)
	require.NoError(t, err)
	return total
}

func (e *historyTestEnv) folderExists(uid, historyID int64) bool {
	_, err := os.Stat(e.dao.GetNoteHistoryFolderPath(uid, historyID))
	return err == nil
}

func TestNoteHistoryRepository_DeleteOldVersions_FiniteKeepsNewestAndUnexpired(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const noteID, uid = int64(1), int64(1)
	now := time.Now()
	cutoff := now.Add(-90 * 24 * time.Hour)

	// 1000 versions: the oldest 400 are expired, the newest 600 are within the cutoff
	// 1000 个版本：最旧 400 个已过期，最新 600 个在 cutoff 内
	ids := env.seedVersions(t, noteID, uid, 1000, 400, cutoff.Add(-24*time.Hour), now)

	require.NoError(t, env.repo.DeleteOldVersions(context.Background(), noteID, cutoff.UnixMilli(), 300, uid))

	require.Equal(t, int64(600), env.versionCount(t, noteID, uid))
	require.False(t, env.folderExists(uid, ids[0]), "expired version 1 folder should be gone")
	require.False(t, env.folderExists(uid, ids[399]), "expired version 400 folder should be gone")
	require.True(t, env.folderExists(uid, ids[400]), "unexpired version 401 must stay")
	require.True(t, env.folderExists(uid, ids[999]), "newest version must stay")
}

func TestNoteHistoryRepository_DeleteOldVersions_ExpiredButWithinNewestNKept(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const noteID, uid = int64(1), int64(1)
	cutoff := time.Now().Add(-90 * 24 * time.Hour)

	// 200 versions, all expired, keep 300: the newest N are kept regardless of age
	// 200 个版本全部过期，keep 为 300：最新 N 个不论新旧都保留
	env.seedVersions(t, noteID, uid, 200, 200, cutoff.Add(-24*time.Hour), cutoff.Add(-24*time.Hour))

	require.NoError(t, env.repo.DeleteOldVersions(context.Background(), noteID, cutoff.UnixMilli(), 300, uid))

	require.Equal(t, int64(200), env.versionCount(t, noteID, uid))
}

func TestNoteHistoryRepository_DeleteOldVersions_ZeroKeepIsNoop(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const noteID, uid = int64(1), int64(1)
	cutoff := time.Now().Add(-90 * 24 * time.Hour)

	// keep 0 = unlimited: even fully expired versions must not be deleted
	// keep 0 = 无限保留：即使全部过期也不得删除
	ids := env.seedVersions(t, noteID, uid, 50, 50, cutoff.Add(-24*time.Hour), cutoff.Add(-24*time.Hour))

	require.NoError(t, env.repo.DeleteOldVersions(context.Background(), noteID, cutoff.UnixMilli(), 0, uid))
	require.NoError(t, env.repo.DeleteOldVersions(context.Background(), noteID, cutoff.UnixMilli(), -1, uid))

	require.Equal(t, int64(50), env.versionCount(t, noteID, uid))
	require.True(t, env.folderExists(uid, ids[0]))
}

func TestNoteHistoryRepository_DeleteByNoteIDs_DeletesRowsAndFoldersOfTargetsOnly(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const uid = int64(1)
	now := time.Now()

	idsNote1 := env.seedVersions(t, 1, uid, 5, 0, now, now)
	idsNote2 := env.seedVersions(t, 2, uid, 3, 0, now, now)
	idsNote3 := env.seedVersions(t, 3, uid, 4, 0, now, now)

	require.NoError(t, env.repo.DeleteByNoteIDs(context.Background(), []int64{1, 2}, uid))

	require.Equal(t, int64(0), env.versionCount(t, 1, uid))
	require.Equal(t, int64(0), env.versionCount(t, 2, uid))
	for _, id := range append(append([]int64{}, idsNote1...), idsNote2...) {
		require.False(t, env.folderExists(uid, id), "history %d folder should be removed", id)
	}

	// note 3 is untouched: rows and both content files remain
	// 笔记 3 不受影响：资料列与两个内容文件都还在
	require.Equal(t, int64(4), env.versionCount(t, 3, uid))
	for _, id := range idsNote3 {
		folder := env.dao.GetNoteHistoryFolderPath(uid, id)
		require.FileExists(t, filepath.Join(folder, "diff.patch"))
		require.FileExists(t, filepath.Join(folder, "content.txt"))
	}
}

func TestNoteHistoryRepository_DeleteByNoteIDs_EmptyAndMissingIDsAreNoops(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const uid = int64(1)
	now := time.Now()
	env.seedVersions(t, 1, uid, 3, 0, now, now)

	require.NoError(t, env.repo.DeleteByNoteIDs(context.Background(), nil, uid))
	require.NoError(t, env.repo.DeleteByNoteIDs(context.Background(), []int64{}, uid))
	require.NoError(t, env.repo.DeleteByNoteIDs(context.Background(), []int64{999}, uid))

	require.Equal(t, int64(3), env.versionCount(t, 1, uid))
}

func TestNoteHistoryRepository_DeleteByNoteIDs_BatchesAcrossBoundary(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const uid = int64(1)
	now := time.Now()

	// 700 note IDs span two note-ID batches (500 + 200); notes with history sit in each batch and
	// note 701 is outside the list.
	// 700 个笔记 ID 会分成两个批次（500 + 200）；两个批次各有一篇有历史的笔记，笔记 701 不在清单内。
	first := env.seedVersions(t, 1, uid, 2, 0, now, now)
	last := env.seedVersions(t, 700, uid, 2, 0, now, now)
	keep := env.seedVersions(t, 701, uid, 2, 0, now, now)

	noteIDs := make([]int64, 0, 700)
	for id := int64(1); id <= 700; id++ {
		noteIDs = append(noteIDs, id)
	}
	require.NoError(t, env.repo.DeleteByNoteIDs(context.Background(), noteIDs, uid))

	require.Equal(t, int64(0), env.versionCount(t, 1, uid))
	require.Equal(t, int64(0), env.versionCount(t, 700, uid))
	require.Equal(t, int64(2), env.versionCount(t, 701, uid))
	for _, id := range append(append([]int64{}, first...), last...) {
		require.False(t, env.folderExists(uid, id))
	}
	for _, id := range keep {
		require.True(t, env.folderExists(uid, id))
	}
}

// ---------------------------------------------------------------------------
// ListMetaByNoteIDCursor
// ---------------------------------------------------------------------------

// collectCursorPages pages through a note's history with the given page size, the way the service does:
// ask for limit+1 rows, keep `limit`, and continue from the last kept row. It returns the pages.
// collectCursorPages 以给定的每页笔数分页读完笔记历史，做法与 service 相同：多取 1 笔判断是否还有下一页，
// 只留 `limit` 笔，并从最后一笔继续。回传各页内容。
func (e *historyTestEnv) collectCursorPages(t *testing.T, noteID, uid, before int64, limit int) [][]*domain.NoteHistory {
	t.Helper()
	var pages [][]*domain.NoteHistory
	var cursorVersion, cursorID int64
	for {
		rows, err := e.repo.ListMetaByNoteIDCursor(context.Background(), noteID, cursorVersion, cursorID, before, limit, uid)
		require.NoError(t, err)
		hasMore := len(rows) > limit
		if hasMore {
			rows = rows[:limit]
		}
		pages = append(pages, rows)
		if !hasMore {
			return pages
		}
		last := rows[len(rows)-1]
		cursorVersion, cursorID = last.Version, last.ID
		require.Less(t, len(pages), 1000, "pagination must terminate")
	}
}

func TestNoteHistoryRepository_ListMetaByNoteIDCursor_PagesTwentyTwentyFive(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const noteID, uid = int64(1), int64(1)
	now := time.Now()
	env.seedVersions(t, noteID, uid, 45, 0, now, now)
	env.seedVersions(t, 2, uid, 3, 0, now, now) // another note, must never leak in

	pages := env.collectCursorPages(t, noteID, uid, 0, 20)

	require.Len(t, pages, 3)
	require.Len(t, pages[0], 20)
	require.Len(t, pages[1], 20)
	require.Len(t, pages[2], 5)
	require.EqualValues(t, 45, pages[0][0].Version, "newest first")
	require.EqualValues(t, 26, pages[0][19].Version)
	require.EqualValues(t, 25, pages[1][0].Version)
	require.EqualValues(t, 1, pages[2][4].Version, "oldest last")
	for _, page := range pages {
		for _, h := range page {
			require.Equal(t, noteID, h.NoteID)
		}
	}
}

func TestNoteHistoryRepository_ListMetaByNoteIDCursor_ReturnsMetadataOnly(t *testing.T) {
	env := setupHistoryTestEnv(t)
	now := time.Now()
	env.seedVersions(t, 1, 1, 1, 0, now, now)

	rows, err := env.repo.ListMetaByNoteIDCursor(context.Background(), 1, 0, 0, 0, 20, 1)

	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "a.md", rows[0].Path)
	require.Equal(t, "hash", rows[0].ContentHash)
	require.Empty(t, rows[0].Content)
	require.Empty(t, rows[0].DiffPatch)
}

func TestNoteHistoryRepository_ListMetaByNoteIDCursor_VersionAddedBetweenPagesDoesNotDuplicate(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const noteID, uid = int64(1), int64(1)
	now := time.Now()
	env.seedVersions(t, noteID, uid, 30, 0, now, now)

	first, err := env.repo.ListMetaByNoteIDCursor(context.Background(), noteID, 0, 0, 0, 20, uid)
	require.NoError(t, err)
	require.Len(t, first, 21)
	seen := map[int64]bool{}
	for _, h := range first[:20] {
		seen[h.ID] = true
	}

	// A new version appears while the user is still scrolling
	// 使用者还在滚动时，笔记又产生了新版本
	_, err = env.repo.Create(context.Background(), &domain.NoteHistory{
		NoteID: noteID, VaultID: 1, Path: "a.md", DiffPatch: "p", Content: "c", ContentHash: "h",
		Version: 31, CreatedAt: now, UpdatedAt: now,
	}, uid)
	require.NoError(t, err)

	last := first[19]
	second, err := env.repo.ListMetaByNoteIDCursor(context.Background(), noteID, last.Version, last.ID, 0, 20, uid)
	require.NoError(t, err)

	require.Len(t, second, 10, "only the 10 older versions remain; the new version 31 is not re-served")
	require.EqualValues(t, 10, second[0].Version, "continues right after the cursor")
	for _, h := range second {
		require.False(t, seen[h.ID], "version %d was already served", h.Version)
	}
}

func TestNoteHistoryRepository_ListMetaByNoteIDCursor_SameVersionDifferentIDsNeitherLostNorDuplicated(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const noteID, uid = int64(1), int64(1)
	now := time.Now()

	// Versions 1..3, with version 3 present three times (what a Migrate merge can produce)
	// 版本 1..3，其中版本 3 出现三次（Migrate 合并历史时可能产生）
	want := map[int64]int64{}
	for _, v := range []int64{1, 2, 3, 3, 3} {
		h, err := env.repo.Create(context.Background(), &domain.NoteHistory{
			NoteID: noteID, VaultID: 1, Path: "a.md", DiffPatch: "p", Content: "c", ContentHash: "h",
			Version: v, CreatedAt: now, UpdatedAt: now,
		}, uid)
		require.NoError(t, err)
		want[h.ID] = v
	}

	// Page size 1 forces every cursor to land inside the run of equal versions
	// 每页 1 笔，让每个 cursor 都落在版本相同的那一段里
	pages := env.collectCursorPages(t, noteID, uid, 0, 1)

	require.Len(t, pages, 5)
	got := map[int64]int64{}
	var order []int64
	for _, page := range pages {
		require.Len(t, page, 1)
		got[page[0].ID] = page[0].Version
		order = append(order, page[0].Version)
	}
	require.Equal(t, want, got, "every row served exactly once")
	require.Equal(t, []int64{3, 3, 3, 2, 1}, order)
}

func TestNoteHistoryRepository_ListMetaByNoteIDCursor_BeforeBoundary(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const noteID, uid = int64(1), int64(1)
	ctx := context.Background()

	day := func(d, h, m, s int) time.Time { return time.Date(2026, 11, d, h, m, s, 0, time.Local) }
	create := func(version int64, at time.Time) {
		_, err := env.repo.Create(ctx, &domain.NoteHistory{
			NoteID: noteID, VaultID: 1, Path: "a.md", DiffPatch: "p", Content: "c", ContentHash: "h",
			Version: version, CreatedAt: at, UpdatedAt: at,
		}, uid)
		require.NoError(t, err)
	}
	create(1, day(1, 9, 0, 0))
	create(2, day(1, 23, 59, 59)) // last second of 11-01: included
	create(3, day(2, 0, 0, 0))    // first second of 11-02: excluded
	create(4, day(2, 12, 0, 0))

	before := day(2, 0, 0, 0).UnixMilli() // "select 2026-11-01" means before the next local midnight
	rows, err := env.repo.ListMetaByNoteIDCursor(ctx, noteID, 0, 0, before, 20, uid)

	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.EqualValues(t, 2, rows[0].Version)
	require.EqualValues(t, 1, rows[1].Version)

	// A bound later than every version behaves like no bound; one earlier than all versions is empty
	// 晚于所有版本的上界等同没有上界；早于所有版本则为空
	all, err := env.repo.ListMetaByNoteIDCursor(ctx, noteID, 0, 0, day(30, 0, 0, 0).UnixMilli(), 20, uid)
	require.NoError(t, err)
	require.Len(t, all, 4)
	none, err := env.repo.ListMetaByNoteIDCursor(ctx, noteID, 0, 0, day(1, 0, 0, 0).UnixMilli(), 20, uid)
	require.NoError(t, err)
	require.Empty(t, none)
}

func TestNoteHistoryRepository_ListMetaByNoteIDCursor_BeforeCombinedWithCursor(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const noteID, uid = int64(1), int64(1)
	oldAt := time.Date(2026, 6, 1, 12, 0, 0, 0, time.Local)
	newAt := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
	// versions 1..30 are old, 31..40 are new
	env.seedVersions(t, noteID, uid, 40, 30, oldAt, newAt)

	before := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local).UnixMilli()
	pages := env.collectCursorPages(t, noteID, uid, before, 20)

	require.Len(t, pages, 2)
	require.Len(t, pages[0], 20)
	require.Len(t, pages[1], 10)
	require.EqualValues(t, 30, pages[0][0].Version, "the 10 newer versions are filtered out")
	require.EqualValues(t, 1, pages[1][9].Version)
}

func TestNoteHistoryRepository_ListMetaByNoteIDCursor_MissingContentFilesStillListed(t *testing.T) {
	env := setupHistoryTestEnv(t)
	const noteID, uid = int64(1), int64(1)
	now := time.Now()
	ids := env.seedVersions(t, noteID, uid, 20, 0, now, now)

	// Version 7's content files are lost on disk
	// 版本 7 的内容文件在磁盘上遗失
	require.NoError(t, os.RemoveAll(env.dao.GetNoteHistoryFolderPath(uid, ids[6])))

	rows, err := env.repo.ListMetaByNoteIDCursor(context.Background(), noteID, 0, 0, 0, 20, uid)

	require.NoError(t, err)
	require.Len(t, rows, 20, "the cursor list still succeeds")

	// The legacy list that reads every content file fails as a whole, which is exactly why the cursor list
	// must not read them
	// 会读取每个内容文件的旧列表会整个失败——这正是 cursor 列表不能读内容文件的原因
	_, _, legacyErr := env.repo.ListByNoteID(context.Background(), noteID, 1, 20, uid)
	require.Error(t, legacyErr)

	// Opening the broken version itself reports the error
	// 开启遗失的那个版本本身才会报错
	_, getErr := env.repo.GetByID(context.Background(), ids[6], uid)
	require.Error(t, getErr)
}
