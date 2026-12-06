package task

import (
	"context"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"go.uber.org/zap"
)

// DbCleanTask 清理任务
type DbCleanTask struct {
	app                      *app.App
	logger                   *zap.Logger
	retentionDuration        time.Duration
	syncLogRetentionDuration time.Duration
	historyKeepVersions      int
}

// Name 返回任务名称
func (t *DbCleanTask) Name() string {
	return "DbCleanup"
}

// LoopInterval 返回执行间隔
func (t *DbCleanTask) LoopInterval() time.Duration {
	return 12 * time.Hour
}

// IsStartupRun 是否立即执行一次
func (t *DbCleanTask) IsStartupRun() bool {
	return true
}

// Run 执行清理任务
func (t *DbCleanTask) Run(ctx context.Context) error {
	// 计算截止时间
	cutoffTime := time.Now().Add(-t.retentionDuration).UnixMilli()

	var errs []error

	// 无限模式（keep 为 0）保护回收桶中的笔记与附件，只清除墓碑；Obsidian 设定不受影响
	// Unlimited mode (keep == 0) protects notes and attachments still in the recycle bin and only removes
	// tombstones; Obsidian settings are unaffected
	protectRecycle := t.historyKeepVersions <= 0

	// 调用各 Service 的 CleanupByTime 方法
	if err := t.app.NoteService.CleanupByTime(ctx, cutoffTime, protectRecycle); err != nil {
		errs = append(errs, err)
		t.logger.Error("cleanup failed",
			zap.String("task", t.Name()),
			zap.String("service", "NoteService"),
			zap.Error(err))
	} else {
		t.logger.Info("cleanup success",
			zap.String("task", t.Name()),
			zap.String("service", "NoteService"))
	}

	if err := t.app.FileService.CleanupByTime(ctx, cutoffTime, protectRecycle); err != nil {
		errs = append(errs, err)
		t.logger.Error("cleanup failed",
			zap.String("task", t.Name()),
			zap.String("service", "FileService"),
			zap.Error(err))
	} else {
		t.logger.Info("cleanup success",
			zap.String("task", t.Name()),
			zap.String("service", "FileService"))
	}

	if err := t.app.SettingService.CleanupByTime(ctx, cutoffTime); err != nil {
		errs = append(errs, err)
		t.logger.Error("cleanup failed",
			zap.String("task", t.Name()),
			zap.String("service", "SettingService"),
			zap.Error(err))
	} else {
		t.logger.Info("cleanup success",
			zap.String("task", t.Name()),
			zap.String("service", "SettingService"))
	}

	// 清理 NoteHistory：无限模式（keep 为 0）不依时间清理任何版本
	// Clean up NoteHistory: unlimited mode (keep == 0) never deletes versions by time
	if t.historyKeepVersions <= 0 {
		t.logger.Info("cleanup skipped, note history is unlimited",
			zap.String("task", t.Name()),
			zap.String("service", "NoteHistoryService"))
	} else if err := t.app.NoteHistoryService.CleanupByTime(ctx, cutoffTime, t.historyKeepVersions); err != nil {
		errs = append(errs, err)
		t.logger.Error("cleanup failed",
			zap.String("task", t.Name()),
			zap.String("service", "NoteHistoryService"),
			zap.Error(err))
	} else {
		t.logger.Info("cleanup success",
			zap.String("task", t.Name()),
			zap.String("service", "NoteHistoryService"))
	}

	// 清理 SyncLog
	syncLogCutoffTime := time.Now().Add(-t.syncLogRetentionDuration).UnixMilli()
	if err := t.app.SyncLogService.CleanupByTime(ctx, syncLogCutoffTime); err != nil {
		errs = append(errs, err)
		t.logger.Error("cleanup failed",
			zap.String("task", t.Name()),
			zap.String("service", "SyncLogService"),
			zap.Error(err))
	} else {
		t.logger.Info("cleanup success",
			zap.String("task", t.Name()),
			zap.String("service", "SyncLogService"))
	}

	// 清理重复记录 (按 Path)
	if err := t.app.NoteService.CleanDuplicateNotesAll(ctx); err != nil {
		errs = append(errs, err)
		t.logger.Error("cleanup duplicate failed",
			zap.String("task", t.Name()),
			zap.String("service", "NoteService"),
			zap.Error(err))
	} else {
		t.logger.Info("cleanup duplicate success",
			zap.String("task", t.Name()),
			zap.String("service", "NoteService"))
	}

	if err := t.app.FileService.CleanDuplicateFilesAll(ctx); err != nil {
		errs = append(errs, err)
		t.logger.Error("cleanup duplicate failed",
			zap.String("task", t.Name()),
			zap.String("service", "FileService"),
			zap.Error(err))
	} else {
		t.logger.Info("cleanup duplicate success",
			zap.String("task", t.Name()),
			zap.String("service", "FileService"))
	}

	// 清理闲置数据库连接 (保持 1 小时闲置)
	t.app.Dao.CleanupConnections(time.Hour)

	if len(errs) > 0 {
		return errs[0] // 返回第一个错误
	}

	return nil
}

// NewDbCleanTask 创建清理任务
func NewDbCleanTask(appContainer *app.App) (Task, error) {
	retentionTimeStr := appContainer.Config().App.SoftDeleteRetentionTime
	if retentionTimeStr == "" {
		return nil, nil
	}
	duration, err := util.ParseDuration(retentionTimeStr)
	if err != nil {
		return nil, err
	}

	if duration <= 0 {
		return nil, nil
	}

	// 解析同步日志保留时间
	syncLogRetentionTimeStr := appContainer.Config().App.SyncLogRetentionTime
	if syncLogRetentionTimeStr == "" {
		syncLogRetentionTimeStr = "30d" // Default
	}
	syncLogDuration, err := util.ParseDuration(syncLogRetentionTimeStr)
	if err != nil {
		syncLogDuration = 30 * 24 * time.Hour // Fallback
	}

	// 笔记历史保留策略取自启动时解析的有效值（0 = 无限保留），与新增版本后的清理共用同一个值
	// Note history retention comes from the value resolved at startup (0 = unlimited),
	// shared with the per-new-version cleanup
	historyKeepVersions, _ := appContainer.NoteHistoryKeep()

	return &DbCleanTask{
		app:                      appContainer,
		logger:                   appContainer.Logger(),
		retentionDuration:        duration,
		syncLogRetentionDuration: syncLogDuration,
		historyKeepVersions:      historyKeepVersions,
	}, nil
}

// init 自动注册清理任务
func init() {
	RegisterWithApp(func(appContainer *app.App) (Task, error) {
		return NewDbCleanTask(appContainer)
	})
}
