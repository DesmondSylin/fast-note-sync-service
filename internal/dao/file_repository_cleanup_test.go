package dao

import (
	"context"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// seedFileRow creates an attachment row and then forces its deletion state and timestamp, because
// Create always stamps UpdatedTimestamp with "now".
// seedFileRow 建立一条附件记录，再强制设置删除状态与时间戳（Create 一律把 UpdatedTimestamp 设为「现在」）。
func seedFileRow(t *testing.T, repo domain.FileRepository, pathHash string, action domain.FileAction, rename, updatedTimestamp int64) {
	t.Helper()
	const uid = int64(1)
	ctx := context.Background()

	created, err := repo.Create(ctx, &domain.File{
		VaultID:     1,
		Path:        pathHash + ".png",
		PathHash:    pathHash,
		ContentHash: "hash-" + pathHash,
		Size:        10,
		Mtime:       1000,
		Ctime:       1000,
		Action:      domain.FileActionCreate,
	}, uid)
	require.NoError(t, err)

	u := repo.(*fileRepository).file(uid).File
	_, err = u.WithContext(ctx).Where(u.ID.Eq(created.ID)).UpdateSimple(
		u.Action.Value(string(action)),
		u.Rename.Value(rename),
		u.UpdatedTimestamp.Value(updatedTimestamp),
	)
	require.NoError(t, err)
}

func fileRowExists(t *testing.T, repo domain.FileRepository, pathHash string) bool {
	t.Helper()
	_, err := repo.GetByPathHash(context.Background(), pathHash, 1, 1)
	if err == gorm.ErrRecordNotFound {
		return false
	}
	require.NoError(t, err)
	return true
}

func TestFileRepository_DeletePhysicalByTime_ProtectRecycleKeepsRecycleBinItems(t *testing.T) {
	repo, cleanup := setupFileRepoTestEnv(t)
	defer cleanup()
	ctx := context.Background()
	const uid = int64(1)

	now := time.Now().UnixMilli()
	cutoff := time.Now().Add(-90 * 24 * time.Hour).UnixMilli()
	expired := cutoff - 24*time.Hour.Milliseconds()

	seedFileRow(t, repo, "recycle", domain.FileActionDelete, 0, expired) // in recycle bin, expired
	seedFileRow(t, repo, "renamed", domain.FileActionDelete, 1, expired) // rename tombstone, expired
	seedFileRow(t, repo, "purged", domain.FileActionDelete, 2, expired)  // permanently deleted tombstone, expired
	seedFileRow(t, repo, "fresh", domain.FileActionDelete, 1, now)       // tombstone, not expired yet
	seedFileRow(t, repo, "active", domain.FileActionModify, 0, expired)  // not deleted at all

	require.NoError(t, repo.DeletePhysicalByTime(ctx, cutoff, uid, true))

	require.True(t, fileRowExists(t, repo, "recycle"), "expired recycle bin item must be protected")
	require.False(t, fileRowExists(t, repo, "renamed"), "expired Rename=1 tombstone must be removed")
	require.False(t, fileRowExists(t, repo, "purged"), "expired Rename=2 tombstone must be removed")
	require.True(t, fileRowExists(t, repo, "fresh"), "unexpired tombstone must stay")
	require.True(t, fileRowExists(t, repo, "active"), "non-deleted file must stay")
}

func TestFileRepository_DeletePhysicalByTime_WithoutProtectDeletesAllExpiredDeleted(t *testing.T) {
	repo, cleanup := setupFileRepoTestEnv(t)
	defer cleanup()
	ctx := context.Background()
	const uid = int64(1)

	now := time.Now().UnixMilli()
	cutoff := time.Now().Add(-90 * 24 * time.Hour).UnixMilli()
	expired := cutoff - 24*time.Hour.Milliseconds()

	seedFileRow(t, repo, "recycle", domain.FileActionDelete, 0, expired)
	seedFileRow(t, repo, "renamed", domain.FileActionDelete, 1, expired)
	seedFileRow(t, repo, "purged", domain.FileActionDelete, 2, expired)
	seedFileRow(t, repo, "fresh", domain.FileActionDelete, 0, now)

	require.NoError(t, repo.DeletePhysicalByTime(ctx, cutoff, uid, false))

	require.False(t, fileRowExists(t, repo, "recycle"))
	require.False(t, fileRowExists(t, repo, "renamed"))
	require.False(t, fileRowExists(t, repo, "purged"))
	require.True(t, fileRowExists(t, repo, "fresh"), "unexpired item must stay")
}
