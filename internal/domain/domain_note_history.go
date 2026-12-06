// Package domain 定义领域模型和接口
package domain

import (
	"context"
	"time"
)

// NoteHistory 笔记历史领域模型
type NoteHistory struct {
	ID            int64
	NoteID        int64
	VaultID       int64
	Path          string
	DiffPatch     string
	Content       string
	ContentHash   string
	ClientName    string
	ClientType    string
	ClientVersion string
	Version       int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// NoteHistoryRepository 笔记历史仓储接口
type NoteHistoryRepository interface {
	// GetByID 根据ID获取历史记录
	GetByID(ctx context.Context, id, uid int64) (*NoteHistory, error)

	// GetByNoteIDAndHash 根据笔记ID和内容哈希获取历史记录
	GetByNoteIDAndHash(ctx context.Context, noteID int64, contentHash string, uid int64) (*NoteHistory, error)

	// Create 创建历史记录
	Create(ctx context.Context, history *NoteHistory, uid int64) (*NoteHistory, error)

	// ListByNoteID 根据笔记ID获取历史记录列表
	ListByNoteID(ctx context.Context, noteID int64, page, pageSize int, uid int64) ([]*NoteHistory, int64, error)

	// GetLatestVersion 获取笔记的最新版本号
	GetLatestVersion(ctx context.Context, noteID, uid int64) (int64, error)

	// Migrate 迁移历史记录（更新 NoteID）
	Migrate(ctx context.Context, oldNoteID, newNoteID, uid int64) error

	// GetNoteIDsWithOldHistory 获取有旧历史记录的笔记ID列表
	// cutoffTime: 截止时间戳（毫秒），返回有早于此时间历史记录的笔记ID
	GetNoteIDsWithOldHistory(ctx context.Context, cutoffTime int64, uid int64) ([]int64, error)

	// DeleteOldVersions 删除旧版本历史记录，保留最近 N 个版本
	// noteID: 笔记ID
	// cutoffTime: 截止时间戳（毫秒），删除早于此时间的记录
	// keepVersions: 保留的最近版本数量
	DeleteOldVersions(ctx context.Context, noteID int64, cutoffTime int64, keepVersions int, uid int64) error

	// Delete 删除指定ID的历史记录
	Delete(ctx context.Context, id, uid int64) error

	// DeleteByVaultID 删除仓库下的所有历史记录（包含物理目录）
	DeleteByVaultID(ctx context.Context, vaultID, uid int64) error

	// ListMetaByNoteIDCursor 以 cursor 分页列出笔记的历史版本 metadata，不读取内容文件（DiffPatch／Content 为空）。
	// 排序为 version DESC, id DESC；cursorVersion > 0 时只回传比 (cursorVersion, cursorID) 更旧的版本，
	// before > 0（毫秒 epoch）时只回传建立时间早于 before 的版本。最多回传 limit+1 笔，调用方用多出的一笔判断是否还有更旧的版本。
	ListMetaByNoteIDCursor(ctx context.Context, noteID, cursorVersion, cursorID, before int64, limit int, uid int64) ([]*NoteHistory, error)

	// DeleteByNoteIDs 删除指定笔记的所有历史记录（资料列与物理目录），分批执行。
	// 数据库删除失败时回错（已删除的批次不回滚，重试时只会处理剩下的）；物理目录删除失败只记录警告。
	// noteIDs 为空时不做任何事。
	DeleteByNoteIDs(ctx context.Context, noteIDs []int64, uid int64) error
}
