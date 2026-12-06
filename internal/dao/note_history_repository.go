// Package dao implements the data access layer
// Package dao 实现数据访问层
package dao

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/model"
	"github.com/haierkeys/fast-note-sync-service/internal/query"
	"github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/logger"
	"github.com/haierkeys/fast-note-sync-service/pkg/timex"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// noteHistoryRepository implements domain.NoteHistoryRepository interface
// noteHistoryRepository 实现 domain.NoteHistoryRepository 接口
type noteHistoryRepository struct {
	dao             *Dao
	customPrefixKey string
}

// NewNoteHistoryRepository creates NoteHistoryRepository instance
// NewNoteHistoryRepository 创建 NoteHistoryRepository 实例
func NewNoteHistoryRepository(dao *Dao) domain.NoteHistoryRepository {
	return &noteHistoryRepository{dao: dao, customPrefixKey: "user_note_history_"}
}

func (r *noteHistoryRepository) GetKey(uid int64) string {
	return r.customPrefixKey + strconv.FormatInt(uid, 10)
}

func init() {
	RegisterModel(ModelConfig{
		Name: "NoteHistory",
		RepoFactory: func(d *Dao) daoDBCustomKey {
			return NewNoteHistoryRepository(d).(daoDBCustomKey)
		},
	})
}

// noteHistory gets the note history query object
// noteHistory 获取笔记历史查询对象
func (r *noteHistoryRepository) noteHistory(uid int64) *query.Query {
	return r.dao.QueryWithOnceInit(func(g *gorm.DB) {
		model.AutoMigrate(g, "NoteHistory")
	}, r.GetKey(uid)+"#noteHistory", r.GetKey(uid))
}

// toDomain converts database model to domain model
// toDomain 将数据库模型转换为领域模型
func (r *noteHistoryRepository) toDomain(m *model.NoteHistory, uid int64) (*domain.NoteHistory, error) {
	if m == nil {
		return nil, nil
	}
	h := &domain.NoteHistory{
		ID:            m.ID,
		NoteID:        m.NoteID,
		VaultID:       m.VaultID,
		Path:          m.Path,
		DiffPatch:     m.DiffPatch,
		Content:       m.Content,
		ContentHash:   m.ContentHash,
		ClientName:    m.ClientName,
		ClientType:    m.ClientType,
		ClientVersion: m.ClientVersion,
		Version:       m.Version,
		CreatedAt:     time.Time(m.CreatedAt),
		UpdatedAt:     time.Time(m.UpdatedAt),
	}
	if err := r.fillHistoryContent(uid, h); err != nil {
		return nil, err
	}
	return h, nil
}

// fillHistoryContent fills history record content and patch
// fillHistoryContent 填充历史记录内容及补丁
func (r *noteHistoryRepository) fillHistoryContent(uid int64, h *domain.NoteHistory) error {
	if h == nil {
		return nil
	}
	folder := r.dao.GetNoteHistoryFolderPath(uid, h.ID)

	// Load patch
	// 加载补丁
	patch, exists, err := r.dao.LoadContentFromFile(folder, "diff.patch")
	if err != nil {
		return err
	}
	if exists {
		h.DiffPatch = patch
	} else if h.DiffPatch != "" {
		if err := r.dao.SaveContentToFile(folder, "diff.patch", h.DiffPatch); err != nil {
			r.dao.Logger().Warn("lazy migration: SaveContentToFile failed for history diff patch",
				zap.Int64(logger.FieldUID, uid),
				zap.Int64("historyId", h.ID),
				zap.String(logger.FieldMethod, "noteHistoryRepository.fillHistoryContent"),
				zap.Error(err),
			)
		}
	} else {
		return fmt.Errorf("history diff patch file not found: %w", os.ErrNotExist)
	}

	// Load content
	// 加载内容
	content, exists, err := r.dao.LoadContentFromFile(folder, "content.txt")
	if err != nil {
		return err
	}
	if exists {
		h.Content = content
	} else if h.Content != "" {
		if err := r.dao.SaveContentToFile(folder, "content.txt", h.Content); err != nil {
			r.dao.Logger().Warn("lazy migration: SaveContentToFile failed for history content",
				zap.Int64(logger.FieldUID, uid),
				zap.Int64("historyId", h.ID),
				zap.String(logger.FieldMethod, "noteHistoryRepository.fillHistoryContent"),
				zap.Error(err),
			)
		}
	} else {
		return fmt.Errorf("history content file not found: %w", os.ErrNotExist)
	}
	return nil
}

// GetByID retrieves history record by ID
// GetByID 根据ID获取历史记录
func (r *noteHistoryRepository) GetByID(ctx context.Context, id, uid int64) (*domain.NoteHistory, error) {
	u := r.noteHistory(uid).NoteHistory
	m, err := u.WithContext(ctx).Where(u.ID.Eq(id)).First()
	if err != nil {
		return nil, err
	}
	return r.toDomain(m, uid)
}

// GetByNoteIDAndHash retrieves history record by note ID and content hash
// GetByNoteIDAndHash 根据笔记ID和内容哈希获取历史记录
func (r *noteHistoryRepository) GetByNoteIDAndHash(ctx context.Context, noteID int64, contentHash string, uid int64) (*domain.NoteHistory, error) {
	u := r.noteHistory(uid).NoteHistory
	m, err := u.WithContext(ctx).Where(u.NoteID.Eq(noteID), u.ContentHash.Eq(contentHash)).First()
	if err != nil {
		return nil, err
	}
	return r.toDomain(m, uid)
}

// Create creates history record
// Create 创建历史记录
func (r *noteHistoryRepository) Create(ctx context.Context, history *domain.NoteHistory, uid int64) (*domain.NoteHistory, error) {
	var result *domain.NoteHistory
	var createErr error

	err := r.dao.ExecuteWrite(ctx, uid, r, func(db *gorm.DB) error {
		u := r.noteHistory(uid).NoteHistory
		m := &model.NoteHistory{
			NoteID:        history.NoteID,
			VaultID:       history.VaultID,
			Path:          history.Path,
			ContentHash:   history.ContentHash,
			ClientName:    history.ClientName,
			ClientType:    history.ClientType,
			ClientVersion: history.ClientVersion,
			Version:       history.Version,
			CreatedAt:     timex.Time(history.CreatedAt),
			UpdatedAt:     timex.Time(history.UpdatedAt),
		}

		// Temporarily store content for file writing
		// 暂存内容用于写文件
		diffPatch := history.DiffPatch
		content := history.Content

		// Do not save large data in the database
		// 不在数据库中保存大数据
		m.DiffPatch = ""
		m.Content = ""

		createErr = u.WithContext(ctx).Create(m)
		if createErr != nil {
			return createErr
		}

		// Save to file
		// 保存到文件
		folder := r.dao.GetNoteHistoryFolderPath(uid, m.ID)
		if err := r.dao.SaveContentToFile(folder, "diff.patch", diffPatch); err != nil {
			return err
		}
		if err := r.dao.SaveContentToFile(folder, "content.txt", content); err != nil {
			return err
		}

		hRes, err := r.toDomain(m, uid)
		if err != nil {
			return err
		}
		result = hRes
		result.DiffPatch = diffPatch
		result.Content = content
		return nil
	})

	if err != nil {
		return nil, err
	}
	return result, nil
}

// ListByNoteID retrieves history record list by note ID
// ListByNoteID 根据笔记ID获取历史记录列表
func (r *noteHistoryRepository) ListByNoteID(ctx context.Context, noteID int64, page, pageSize int, uid int64) ([]*domain.NoteHistory, int64, error) {
	u := r.noteHistory(uid).NoteHistory
	q := u.WithContext(ctx).Where(u.NoteID.Eq(noteID))

	count, err := q.Count()
	if err != nil {
		return nil, 0, err
	}

	modelList, err := q.Order(u.Version.Desc()).
		Limit(pageSize).
		Offset(app.GetPageOffset(page, pageSize)).
		Find()
	if err != nil {
		return nil, 0, err
	}

	var results []*domain.NoteHistory
	for _, m := range modelList {
		h, err := r.toDomain(m, uid)
		if err != nil {
			return nil, 0, err
		}
		results = append(results, h)
	}
	return results, count, nil
}

// toDomainMeta converts a database model to a domain model WITHOUT touching the content files, so listing
// stays cheap and a version whose files are missing can still be listed (DiffPatch/Content stay empty).
// toDomainMeta 将数据库模型转换为领域模型，但不读取内容文件：列表保持低成本，内容文件缺失的版本仍能被列出
// （DiffPatch／Content 保持为空）。
func (r *noteHistoryRepository) toDomainMeta(m *model.NoteHistory) *domain.NoteHistory {
	return &domain.NoteHistory{
		ID:            m.ID,
		NoteID:        m.NoteID,
		VaultID:       m.VaultID,
		Path:          m.Path,
		ContentHash:   m.ContentHash,
		ClientName:    m.ClientName,
		ClientType:    m.ClientType,
		ClientVersion: m.ClientVersion,
		Version:       m.Version,
		CreatedAt:     time.Time(m.CreatedAt),
		UpdatedAt:     time.Time(m.UpdatedAt),
	}
}

// ListMetaByNoteIDCursor lists history metadata of a note with keyset pagination (version DESC, id DESC).
// It never counts and never reads content files. The id tiebreaker matters because Migrate can merge the
// history of an old note into a new one, so a version number is not guaranteed to be unique per note.
// ListMetaByNoteIDCursor 以 keyset 分页（version DESC, id DESC）列出笔记的历史 metadata。
// 不做 count，也不读内容文件。需要 id 作为次要排序，是因为改名时 Migrate 会把旧笔记的历史并入新笔记，
// 版本号不保证在单一笔记内唯一。
func (r *noteHistoryRepository) ListMetaByNoteIDCursor(ctx context.Context, noteID, cursorVersion, cursorID, before int64, limit int, uid int64) ([]*domain.NoteHistory, error) {
	u := r.noteHistory(uid).NoteHistory
	q := u.WithContext(ctx).Where(u.NoteID.Eq(noteID))
	if before > 0 {
		q = q.Where(u.CreatedAt.Lt(timex.Time(time.UnixMilli(before))))
	}

	db := q.UnderlyingDB()
	if cursorVersion > 0 {
		db = db.Where("(version < ? OR (version = ? AND id < ?))", cursorVersion, cursorVersion, cursorID)
	}

	var models []*model.NoteHistory
	if err := db.Order("version DESC, id DESC").Limit(limit + 1).Find(&models).Error; err != nil {
		return nil, err
	}

	results := make([]*domain.NoteHistory, 0, len(models))
	for _, m := range models {
		results = append(results, r.toDomainMeta(m))
	}
	return results, nil
}

// GetLatestVersion retrieves the latest version number of the note
// GetLatestVersion 获取笔记的最新版本号
func (r *noteHistoryRepository) GetLatestVersion(ctx context.Context, noteID, uid int64) (int64, error) {
	u := r.noteHistory(uid).NoteHistory
	m, err := u.WithContext(ctx).Where(u.NoteID.Eq(noteID)).Order(u.Version.Desc()).First()
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return 0, nil
		}
		return 0, err
	}
	return m.Version, nil
}

// Migrate migrates history records (update NoteID)
// Migrate 迁移历史记录（更新 NoteID）
func (r *noteHistoryRepository) Migrate(ctx context.Context, oldNoteID, newNoteID, uid int64) error {
	return r.dao.ExecuteWrite(ctx, uid, r, func(db *gorm.DB) error {
		u := r.noteHistory(uid).NoteHistory
		_, err := u.WithContext(ctx).Where(u.NoteID.Eq(oldNoteID)).Update(u.NoteID, newNoteID)
		return err
	})
}

// GetNoteIDsWithOldHistory retrieves note ID list with old history records
// GetNoteIDsWithOldHistory 获取有旧历史记录的笔记ID列表
func (r *noteHistoryRepository) GetNoteIDsWithOldHistory(ctx context.Context, cutoffTime int64, uid int64) ([]int64, error) {
	u := r.noteHistory(uid).NoteHistory
	cutoffTimeValue := timex.Time(time.UnixMilli(cutoffTime))
	var noteIDs []int64
	err := u.WithContext(ctx).
		Where(u.CreatedAt.Lt(cutoffTimeValue)).
		Distinct(u.NoteID).
		Pluck(u.NoteID, &noteIDs)
	if err != nil {
		return nil, err
	}
	return noteIDs, nil
}

// DeleteOldVersions deletes old version history records, keeping the most recent N versions
// DeleteOldVersions 删除旧版本历史记录，保留最近 N 个版本
func (r *noteHistoryRepository) DeleteOldVersions(ctx context.Context, noteID int64, cutoffTime int64, keepVersions int, uid int64) error {
	// keepVersions <= 0 means unlimited retention, nothing may be deleted by time
	// keepVersions <= 0 表示无限保留，不得依时间删除任何版本
	if keepVersions <= 0 {
		return nil
	}

	return r.dao.ExecuteWrite(ctx, uid, r, func(db *gorm.DB) error {
		u := r.noteHistory(uid).NoteHistory

		// First get the minimum version number of the most recent N versions to be retained
		// 先获取需要保留的最近 N 个版本的最小版本号
		var minKeepVersion int64 = 0
		histories, err := u.WithContext(ctx).
			Where(u.NoteID.Eq(noteID)).
			Order(u.Version.Desc()).
			Limit(keepVersions).
			Find()
		if err != nil {
			return err
		}
		if len(histories) > 0 {
			minKeepVersion = histories[len(histories)-1].Version
		}

		cutoffTimeValue := timex.Time(time.UnixMilli(cutoffTime))

		// Query history record IDs to be deleted
		// Query history record IDs to be deleted
		// 查询需要删除的历史记录ID
		var toDeleteIDs []int64
		q := u.WithContext(ctx).
			Where(u.NoteID.Eq(noteID)).
			Where(u.CreatedAt.Lt(cutoffTimeValue))

		if minKeepVersion > 0 {
			q = q.Where(u.Version.Lt(minKeepVersion))
		}

		histories, err = q.Find()
		if err != nil {
			return err
		}

		for _, h := range histories {
			toDeleteIDs = append(toDeleteIDs, h.ID)
		}

		if len(toDeleteIDs) == 0 {
			return nil
		}

		// Delete database records
		// 删除数据库记录
		_, err = u.WithContext(ctx).Where(u.ID.In(toDeleteIDs...)).Delete()
		if err != nil {
			return err
		}

		// Delete associated files
		// 删除关联的文件
		for _, id := range toDeleteIDs {
			folder := r.dao.GetNoteHistoryFolderPath(uid, id)
			if err := r.dao.RemoveContentFolder(folder); err != nil {
				r.dao.Logger().Warn("failed to delete history folder",
					zap.Int64(logger.FieldUID, uid),
					zap.Int64("historyId", id),
					zap.String("folder", folder),
					zap.Error(err),
				)
			}
		}

		return nil
	})
}

// Delete deletes the history record with the specified ID
// Delete 删除指定ID的历史记录
func (r *noteHistoryRepository) Delete(ctx context.Context, id, uid int64) error {
	return r.dao.ExecuteWrite(ctx, uid, r, func(db *gorm.DB) error {
		u := r.noteHistory(uid).NoteHistory

		// 删除数据库记录
		_, err := u.WithContext(ctx).Where(u.ID.Eq(id)).Delete()
		if err != nil {
			return err
		}

		// Delete associated files
		// 删除关联的文件
		folder := r.dao.GetNoteHistoryFolderPath(uid, id)
		if err := r.dao.RemoveContentFolder(folder); err != nil {
			r.dao.Logger().Warn("failed to delete history folder",
				zap.Int64(logger.FieldUID, uid),
				zap.Int64("historyId", id),
				zap.String("folder", folder),
				zap.Error(err),
			)
		}

		return nil
	})
}

// DeleteByVaultID physically deletes all history in a vault
// DeleteByVaultID 物理删除仓库下的所有历史记录
func (r *noteHistoryRepository) DeleteByVaultID(ctx context.Context, vaultID, uid int64) error {
	return r.dao.ExecuteWrite(ctx, uid, r, func(db *gorm.DB) error {
		u := r.noteHistory(uid).NoteHistory

		// 查找该仓库下的所有历史记录 ID
		histories, err := u.WithContext(ctx).Where(u.VaultID.Eq(vaultID)).Select(u.ID).Find()
		if err != nil {
			return err
		}

		if len(histories) == 0 {
			return nil
		}

		var ids []int64
		for _, h := range histories {
			ids = append(ids, h.ID)
		}

		// 从数据库删除
		_, err = u.WithContext(ctx).Where(u.VaultID.Eq(vaultID)).Delete()
		if err != nil {
			return err
		}

		// 删除物理文件夹
		for _, id := range ids {
			folder := r.dao.GetNoteHistoryFolderPath(uid, id)
			_ = r.dao.RemoveContentFolder(folder)
		}

		return nil
	})
}

// historyDeleteBatchSize bounds the number of note IDs / history IDs per SQL statement, staying well
// under SQLite's bound-variable limit.
// historyDeleteBatchSize 限制单条 SQL 的笔记 ID／历史 ID 数量，远低于 SQLite 的绑定变量上限。
const historyDeleteBatchSize = 500

// DeleteByNoteIDs deletes all history of the given notes in batches. Rows are removed before folders, so a
// failed batch leaves its remaining rows (and their content) intact and a retry can finish the job.
// DeleteByNoteIDs 分批删除指定笔记的所有历史记录。先删资料列再删目录，所以失败的批次会保留剩下的资料列与内容，重试即可完成。
func (r *noteHistoryRepository) DeleteByNoteIDs(ctx context.Context, noteIDs []int64, uid int64) error {
	for start := 0; start < len(noteIDs); start += historyDeleteBatchSize {
		batch := noteIDs[start:min(start+historyDeleteBatchSize, len(noteIDs))]

		// deletedIDs only holds rows that are really gone, so their folders are cleaned up even when
		// a later chunk fails
		// deletedIDs 只记录确实已删除的资料列，所以即使后面的区块失败，它们的目录仍会被清理
		var deletedIDs []int64
		err := r.dao.ExecuteWrite(ctx, uid, r, func(db *gorm.DB) error {
			deletedIDs = deletedIDs[:0]
			u := r.noteHistory(uid).NoteHistory

			rows, err := u.WithContext(ctx).Where(u.NoteID.In(batch...)).Select(u.ID).Find()
			if err != nil {
				return err
			}
			historyIDs := make([]int64, 0, len(rows))
			for _, row := range rows {
				historyIDs = append(historyIDs, row.ID)
			}

			// Delete by the exact IDs we found, so a version created concurrently is never
			// removed without its folder being cleaned up
			// 依查到的确切 ID 删除，避免并发新增的版本被删除资料列却没清理目录
			for i := 0; i < len(historyIDs); i += historyDeleteBatchSize {
				chunk := historyIDs[i:min(i+historyDeleteBatchSize, len(historyIDs))]
				if _, err := u.WithContext(ctx).Where(u.ID.In(chunk...)).Delete(); err != nil {
					return err
				}
				deletedIDs = append(deletedIDs, chunk...)
			}
			return nil
		})

		for _, id := range deletedIDs {
			folder := r.dao.GetNoteHistoryFolderPath(uid, id)
			if rmErr := r.dao.RemoveContentFolder(folder); rmErr != nil {
				r.dao.Logger().Warn("failed to delete history folder",
					zap.Int64(logger.FieldUID, uid),
					zap.Int64("historyId", id),
					zap.String("folder", folder),
					zap.Error(rmErr),
				)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Ensure noteHistoryRepository implements domain.NoteHistoryRepository interface
// 确保 noteHistoryRepository 实现了 domain.NoteHistoryRepository 接口
var _ domain.NoteHistoryRepository = (*noteHistoryRepository)(nil)
