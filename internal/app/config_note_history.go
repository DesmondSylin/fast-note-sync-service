package app

import (
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"go.uber.org/zap"
)

const (
	// NoteHistoryKeepSourceExplicit means app.note-history-keep-versions is set and valid.
	// NoteHistoryKeepSourceExplicit 表示 app.note-history-keep-versions 已设置且合法。
	NoteHistoryKeepSourceExplicit = "explicit"
	// NoteHistoryKeepSourceInherited means the value falls back to app.history-keep-versions.
	// NoteHistoryKeepSourceInherited 表示沿用 app.history-keep-versions 的值。
	NoteHistoryKeepSourceInherited = "inherited"

	// defaultNoteHistoryKeepVersions is used when neither key yields a usable value.
	// defaultNoteHistoryKeepVersions 在两个 key 都没有可用值时使用。
	defaultNoteHistoryKeepVersions = 100
	// minNoteHistoryKeepVersions is the smallest accepted finite N.
	// minNoteHistoryKeepVersions 是允许的最小有限 N。
	minNoteHistoryKeepVersions = 100
)

// ValidNoteHistoryKeepVersions reports whether v is an accepted note history retention value:
// 0 (unlimited) or any N >= 100.
// ValidNoteHistoryKeepVersions 判断 v 是否为合法的笔记历史保留值：0（无限）或任意 N >= 100。
func ValidNoteHistoryKeepVersions(v int) bool {
	return v == 0 || v >= minNoteHistoryKeepVersions
}

// ResolveNoteHistoryKeep resolves the effective note history retention from the settings.
// It returns the keep value (0 = unlimited) and where it came from. A new key that is unset
// or invalid falls back to app.history-keep-versions; an invalid new key is logged as a warning
// instead of failing startup (only the admin API rejects invalid writes).
// ResolveNoteHistoryKeep 从设置解析笔记历史的有效保留值，返回 keep（0 = 无限）与来源。
// 新 key 未设置或不合法时沿用 app.history-keep-versions；不合法的新 key 只记录警告，不阻止启动
// （只有管理 API 写入时才会拒绝）。
func ResolveNoteHistoryKeep(settings *config.AppSettings, logger *zap.Logger) (keep int, source string) {
	if settings.NoteHistoryKeepVersions != nil {
		v := *settings.NoteHistoryKeepVersions
		if ValidNoteHistoryKeepVersions(v) {
			return v, NoteHistoryKeepSourceExplicit
		}
		if logger != nil {
			logger.Warn("invalid app.note-history-keep-versions, falling back to app.history-keep-versions",
				zap.Int("value", v))
		}
	}

	if settings.HistoryKeepVersions != nil && *settings.HistoryKeepVersions >= 0 {
		return *settings.HistoryKeepVersions, NoteHistoryKeepSourceInherited
	}
	return defaultNoteHistoryKeepVersions, NoteHistoryKeepSourceInherited
}
