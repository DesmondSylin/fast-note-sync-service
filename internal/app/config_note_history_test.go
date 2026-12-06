package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func loadNoteHistoryTestConfig(t *testing.T, appYAML string) (*AppConfig, string) {
	t.Helper()
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	content := "app:\n" + appYAML
	require.NoError(t, os.WriteFile(configPath, []byte(content), 0644))
	cfg, _, err := LoadConfig(configPath)
	require.NoError(t, err)
	return cfg, configPath
}

func TestResolveNoteHistoryKeep(t *testing.T) {
	tests := []struct {
		name       string
		yaml       string
		wantKeep   int
		wantSource string
	}{
		{"new key 0 is unlimited", "  note-history-keep-versions: 0\n", 0, NoteHistoryKeepSourceExplicit},
		{"new key 300", "  note-history-keep-versions: 300\n", 300, NoteHistoryKeepSourceExplicit},
		{"new key 50", "  note-history-keep-versions: 50\n", 100, NoteHistoryKeepSourceInherited},
		{"new key negative", "  note-history-keep-versions: -1\n", 100, NoteHistoryKeepSourceInherited},
		{"only legacy key 300", "  history-keep-versions: 300\n", 300, NoteHistoryKeepSourceInherited},
		{"only legacy key 0", "  history-keep-versions: 0\n", 0, NoteHistoryKeepSourceInherited},
		{"neither key", "  default-page-size: 10\n", 100, NoteHistoryKeepSourceInherited},
		{"new key wins over legacy", "  history-keep-versions: 300\n  note-history-keep-versions: 0\n", 0, NoteHistoryKeepSourceExplicit},
		{"invalid new key inherits legacy", "  history-keep-versions: 300\n  note-history-keep-versions: 50\n", 300, NoteHistoryKeepSourceInherited},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, _ := loadNoteHistoryTestConfig(t, tt.yaml)
			keep, source := ResolveNoteHistoryKeep(&cfg.App, nil)
			require.Equal(t, tt.wantKeep, keep)
			require.Equal(t, tt.wantSource, source)
		})
	}
}

func TestResolveNoteHistoryKeepWarnsOnInvalidNewKey(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	cfg, _ := loadNoteHistoryTestConfig(t, "  note-history-keep-versions: 50\n")

	keep, source := ResolveNoteHistoryKeep(&cfg.App, zap.New(core))

	require.Equal(t, 100, keep)
	require.Equal(t, NoteHistoryKeepSourceInherited, source)
	require.Equal(t, 1, logs.Len(), "invalid value should log exactly one warning")
}

func TestResolveNoteHistoryKeepDoesNotWarnOnValidOrUnset(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	for _, yaml := range []string{"  note-history-keep-versions: 0\n", "  note-history-keep-versions: 300\n", "  default-page-size: 10\n"} {
		cfg, _ := loadNoteHistoryTestConfig(t, yaml)
		ResolveNoteHistoryKeep(&cfg.App, zap.New(core))
	}
	require.Equal(t, 0, logs.Len())
}

func TestValidNoteHistoryKeepVersions(t *testing.T) {
	for _, v := range []int{0, 100, 101, 300, 5000} {
		require.True(t, ValidNoteHistoryKeepVersions(v), "%d should be valid", v)
	}
	for _, v := range []int{-1, 1, 50, 99} {
		require.False(t, ValidNoteHistoryKeepVersions(v), "%d should be invalid", v)
	}
}

func TestLoadConfigKeepsNoteHistoryKeyNilWhenUnset(t *testing.T) {
	cfg, _ := loadNoteHistoryTestConfig(t, "  history-keep-versions: 300\n")
	require.Nil(t, cfg.App.NoteHistoryKeepVersions, "defaults.Set must not fill the new key")
	require.NotNil(t, cfg.App.HistoryKeepVersions)
	require.Equal(t, 300, *cfg.App.HistoryKeepVersions)
}

func TestSaveDoesNotWriteNilNoteHistoryKey(t *testing.T) {
	cfg, configPath := loadNoteHistoryTestConfig(t, "  history-keep-versions: 300\n")

	require.NoError(t, cfg.Save())

	saved, err := os.ReadFile(configPath)
	require.NoError(t, err)
	require.NotContains(t, string(saved), "note-history-keep-versions")

	// The legacy key is still persisted, so inheriting keeps working after Save.
	reloaded, _, err := LoadConfig(configPath)
	require.NoError(t, err)
	keep, source := ResolveNoteHistoryKeep(&reloaded.App, nil)
	require.Equal(t, 300, keep)
	require.Equal(t, NoteHistoryKeepSourceInherited, source)
}

func TestSaveWritesExplicitZeroNoteHistoryKey(t *testing.T) {
	cfg, configPath := loadNoteHistoryTestConfig(t, "  history-keep-versions: 300\n  note-history-keep-versions: 0\n")

	require.NoError(t, cfg.Save())

	saved, err := os.ReadFile(configPath)
	require.NoError(t, err)
	require.Contains(t, string(saved), "note-history-keep-versions: 0")

	reloaded, _, err := LoadConfig(configPath)
	require.NoError(t, err)
	require.NotNil(t, reloaded.App.NoteHistoryKeepVersions)
	keep, source := ResolveNoteHistoryKeep(&reloaded.App, nil)
	require.Equal(t, 0, keep)
	require.Equal(t, NoteHistoryKeepSourceExplicit, source)
	require.Equal(t, 300, *reloaded.App.HistoryKeepVersions, "legacy key must be untouched")
}
