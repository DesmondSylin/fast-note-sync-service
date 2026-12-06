package service_test

import (
	"context"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	domainmocks "github.com/haierkeys/fast-note-sync-service/internal/domain/mocks"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// newHistoryProcessFixture wires a NoteHistoryService whose ProcessDelay creates one new version
// (so cleanupExcessVersions runs afterwards) over mocked repositories.
// newHistoryProcessFixture 建立一个 NoteHistoryService，其 ProcessDelay 会产生一个新版本
// （随后触发 cleanupExcessVersions），repository 皆为 mock。
func newHistoryProcessFixture(t *testing.T, keep int) (service.NoteHistoryService, *domainmocks.MockNoteHistoryRepository) {
	t.Helper()
	const noteID, uid = int64(7), int64(1)

	noteRepo := &domainmocks.MockNoteRepository{}
	historyRepo := &domainmocks.MockNoteHistoryRepository{}

	noteRepo.On("GetByID", mock.Anything, noteID, uid).Return(&domain.Note{
		ID:                      noteID,
		VaultID:                 1,
		Path:                    "a.md",
		Content:                 "new content",
		ContentHash:             "new-hash",
		ContentLastSnapshot:     "old content",
		ContentLastSnapshotHash: "old-hash",
	}, nil)
	historyRepo.On("GetLatestVersion", mock.Anything, noteID, uid).Return(int64(1000), nil)
	historyRepo.On("Create", mock.Anything, mock.Anything, uid).Return(&domain.NoteHistory{ID: 9999}, nil)
	noteRepo.On("UpdateSnapshot", mock.Anything, "new content", "new-hash", int64(1001), noteID, uid).Return(nil)

	svc := service.NewNoteHistoryService(historyRepo, noteRepo, nil, nil, nil, nil, nil, nil, zap.NewNop(),
		&service.AppServiceConfig{NoteHistoryKeepVersions: keep})
	return svc, historyRepo
}

// expectVersionCount mocks the two ListByNoteID calls cleanupExcessVersions makes: page 1/size 1 returns
// the total count, page `total`/size 1 returns the oldest version.
// expectVersionCount mock cleanupExcessVersions 的两次 ListByNoteID 调用：第 1 页/每页 1 笔带回总数，
// 第 total 页/每页 1 笔返回最旧版本。
func expectVersionCount(historyRepo *domainmocks.MockNoteHistoryRepository, total int64, oldestID int64) {
	const noteID, uid = int64(7), int64(1)
	historyRepo.On("ListByNoteID", mock.Anything, noteID, 1, 1, uid).
		Return([]*domain.NoteHistory{{ID: 1, Version: total}}, total, nil)
	if total > 1 {
		historyRepo.On("ListByNoteID", mock.Anything, noteID, int(total), 1, uid).
			Return([]*domain.NoteHistory{{ID: oldestID, Version: 1}}, total, nil)
	}
}

func TestNoteHistory_CleanupExcessVersions_UnlimitedNeverDeletes(t *testing.T) {
	svc, historyRepo := newHistoryProcessFixture(t, 0)

	require.NoError(t, svc.ProcessDelay(context.Background(), 7, 1))

	// keep == 0: no counting and no deletion, even with 1000+ versions
	// keep == 0：不计数也不删除，即使有 1000 多个版本
	historyRepo.AssertNotCalled(t, "ListByNoteID", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	historyRepo.AssertNotCalled(t, "Delete", mock.Anything, mock.Anything, mock.Anything)
}

func TestNoteHistory_CleanupExcessVersions_DeletesOldestWhenOverLimit(t *testing.T) {
	svc, historyRepo := newHistoryProcessFixture(t, 100)
	expectVersionCount(historyRepo, 101, 5001)
	historyRepo.On("Delete", mock.Anything, int64(5001), int64(1)).Return(nil)

	require.NoError(t, svc.ProcessDelay(context.Background(), 7, 1))

	historyRepo.AssertNumberOfCalls(t, "Delete", 1)
	historyRepo.AssertCalled(t, "Delete", mock.Anything, int64(5001), int64(1))
}

func TestNoteHistory_CleanupExcessVersions_FarOverLimitDeletesOnlyOne(t *testing.T) {
	svc, historyRepo := newHistoryProcessFixture(t, 300)
	expectVersionCount(historyRepo, 1001, 6001)
	historyRepo.On("Delete", mock.Anything, int64(6001), int64(1)).Return(nil)

	require.NoError(t, svc.ProcessDelay(context.Background(), 7, 1))

	// N is a soft cap: a note far over N loses exactly its single oldest version per new version
	// N 是宽松上限：远超过 N 的笔记，每产生一个新版本只会少掉最旧的那 1 个
	historyRepo.AssertNumberOfCalls(t, "Delete", 1)
	historyRepo.AssertCalled(t, "Delete", mock.Anything, int64(6001), int64(1))
}

func TestNoteHistory_CleanupExcessVersions_AtLimitKeepsAll(t *testing.T) {
	svc, historyRepo := newHistoryProcessFixture(t, 100)
	expectVersionCount(historyRepo, 100, 5001)

	require.NoError(t, svc.ProcessDelay(context.Background(), 7, 1))

	historyRepo.AssertNotCalled(t, "Delete", mock.Anything, mock.Anything, mock.Anything)
}

func TestNoteHistory_CleanupExcessVersions_ListFailureDoesNotFailProcessDelay(t *testing.T) {
	svc, historyRepo := newHistoryProcessFixture(t, 100)
	historyRepo.On("ListByNoteID", mock.Anything, int64(7), 1, 1, int64(1)).
		Return(nil, int64(0), context.DeadlineExceeded)

	require.NoError(t, svc.ProcessDelay(context.Background(), 7, 1))

	historyRepo.AssertNotCalled(t, "Delete", mock.Anything, mock.Anything, mock.Anything)
}

func TestNoteHistory_CleanupByTime_UnlimitedKeepIsNoop(t *testing.T) {
	historyRepo := &domainmocks.MockNoteHistoryRepository{}
	svc := service.NewNoteHistoryService(historyRepo, nil, nil, nil, nil, nil, nil, nil, zap.NewNop(),
		&service.AppServiceConfig{NoteHistoryKeepVersions: 0})

	// userRepo is nil: any attempt to enumerate users or touch history would panic or hit the mock
	// userRepo 为 nil：任何枚举用户或碰历史的动作都会 panic 或打到 mock
	require.NoError(t, svc.CleanupByTime(context.Background(), 1, 0))

	historyRepo.AssertNotCalled(t, "GetNoteIDsWithOldHistory", mock.Anything, mock.Anything, mock.Anything)
	historyRepo.AssertNotCalled(t, "DeleteOldVersions", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}
