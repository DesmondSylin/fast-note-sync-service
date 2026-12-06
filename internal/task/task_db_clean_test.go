package task

import (
	"context"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dao"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	servicemocks "github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// stubSyncLogService only implements the one method DbCleanTask calls; the embedded nil interface makes any
// other call panic loudly.
// stubSyncLogService 只实现 DbCleanTask 会调用的那个方法；内嵌的 nil 接口会让任何其他调用直接 panic。
type stubSyncLogService struct {
	service.SyncLogService
}

func (stubSyncLogService) CleanupByTime(ctx context.Context, cutoffTime int64) error { return nil }

type dbCleanFixture struct {
	task    *DbCleanTask
	note    *servicemocks.MockNoteService
	file    *servicemocks.MockFileService
	setting *servicemocks.MockSettingService
	history *servicemocks.MockNoteHistoryService
}

func newDbCleanFixture(t *testing.T, keep int) *dbCleanFixture {
	t.Helper()
	f := &dbCleanFixture{
		note:    &servicemocks.MockNoteService{},
		file:    &servicemocks.MockFileService{},
		setting: &servicemocks.MockSettingService{},
		history: &servicemocks.MockNoteHistoryService{},
	}
	f.note.On("CleanupByTime", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	f.note.On("CleanDuplicateNotesAll", mock.Anything).Return(nil)
	f.file.On("CleanupByTime", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	f.file.On("CleanDuplicateFilesAll", mock.Anything).Return(nil)
	f.setting.On("CleanupByTime", mock.Anything, mock.Anything).Return(nil)
	f.history.On("CleanupByTime", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	a := app.NewTestApp(&app.Services{
		NoteService:        f.note,
		FileService:        f.file,
		SettingService:     f.setting,
		NoteHistoryService: f.history,
		SyncLogService:     stubSyncLogService{},
	})
	a.Dao = dao.New(nil, context.Background())

	f.task = &DbCleanTask{
		app:                      a,
		logger:                   zap.NewNop(),
		retentionDuration:        90 * 24 * time.Hour,
		syncLogRetentionDuration: 30 * 24 * time.Hour,
		historyKeepVersions:      keep,
	}
	return f
}

func TestDbCleanTask_Run_UnlimitedKeepSkipsHistoryAndProtectsRecycleBin(t *testing.T) {
	f := newDbCleanFixture(t, 0)

	require.NoError(t, f.task.Run(context.Background()))

	// Notes and attachments are told to protect the recycle bin
	// 笔记与附件被告知要保护回收桶
	f.note.AssertCalled(t, "CleanupByTime", mock.Anything, mock.Anything, true)
	f.file.AssertCalled(t, "CleanupByTime", mock.Anything, mock.Anything, true)
	// Note history is never cleaned by time in unlimited mode
	// 无限模式下笔记历史绝不依时间清理
	f.history.AssertNotCalled(t, "CleanupByTime", mock.Anything, mock.Anything, mock.Anything)
	// Obsidian settings keep being cleaned as before
	// Obsidian 设定照旧清理
	f.setting.AssertCalled(t, "CleanupByTime", mock.Anything, mock.Anything)
}

func TestDbCleanTask_Run_FiniteKeepCleansHistoryAndDoesNotProtectRecycleBin(t *testing.T) {
	f := newDbCleanFixture(t, 300)

	require.NoError(t, f.task.Run(context.Background()))

	f.note.AssertCalled(t, "CleanupByTime", mock.Anything, mock.Anything, false)
	f.file.AssertCalled(t, "CleanupByTime", mock.Anything, mock.Anything, false)
	f.history.AssertCalled(t, "CleanupByTime", mock.Anything, mock.Anything, 300)
	f.setting.AssertCalled(t, "CleanupByTime", mock.Anything, mock.Anything)
}

func TestNewDbCleanTask_UsesResolvedNoteHistoryKeep(t *testing.T) {
	a := app.NewTestApp(&app.Services{})
	a.Config().App.SoftDeleteRetentionTime = "90d"

	created, err := NewDbCleanTask(a)
	require.NoError(t, err)

	// With nothing configured the resolved value is the shared default 100, not the old DbCleanTask-only 10
	// 什么都没设置时，有效值是共用的默认 100，而不是过去 DbCleanTask 独有的 10
	keep, source := a.NoteHistoryKeep()
	require.Equal(t, 100, keep)
	require.Equal(t, app.NoteHistoryKeepSourceInherited, source)
	require.Equal(t, 100, created.(*DbCleanTask).historyKeepVersions)
}

func TestNewDbCleanTask_NoRetentionTimeMeansNoTask(t *testing.T) {
	a := app.NewTestApp(&app.Services{})

	created, err := NewDbCleanTask(a)

	require.NoError(t, err)
	require.Nil(t, created)
}
