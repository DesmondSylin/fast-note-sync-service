// Package syncfixture provides a disposable single-vault SQLite service for router tests.
package syncfixture

import (
	"context"
	"testing"

	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dao"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"go.uber.org/zap"
)

type vault struct{ service.VaultService }

func (vault) GetByName(context.Context, int64, string) (*domain.Vault, error) {
	return &domain.Vault{ID: 1, Name: "T"}, nil
}
func (v vault) GetOrCreate(ctx context.Context, uid int64, name string) (*domain.Vault, error) {
	return v.GetByName(ctx, uid, name)
}
func (vault) MustGetID(context.Context, int64, string) (int64, error)           { return 1, nil }
func (vault) UpdateNoteStats(context.Context, int64, int64, int64, int64) error { return nil }
func (vault) UpdateFileStats(context.Context, int64, int64, int64, int64) error { return nil }

// Avoid background folder indexing after the test closes SQLite.
type noIndex struct{ service.FolderService }

func (noIndex) SyncResourceFID(context.Context, int64, int64, []int64, []int64) error { return nil }

type Fixture struct {
	App     *app.App
	Notes   domain.NoteRepository
	Files   domain.FileRepository
	Folders domain.FolderRepository
}

func New(t *testing.T) *Fixture {
	t.Helper()
	t.Chdir(t.TempDir())
	d := dao.New(nil, context.Background(),
		dao.WithConfig(&config.DatabaseConfig{
			Type: "sqlite", Path: "db.sqlite3",
			MaxOpenConns: util.Ptr(1), EnableWriteQueue: util.Ptr(false),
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
	})
	n, f, folders := dao.NewNoteRepository(d), dao.NewFileRepository(d), dao.NewFolderRepository(d)
	a := app.NewTestApp(&app.Services{
		VaultService:  vault{},
		NoteService:   service.NewNoteService(nil, n, nil, f, nil, dao.NewNoteHistoryRepository(d), vault{}, noIndex{}, nil, nil, nil, nil),
		FileService:   service.NewFileService(nil, f, n, vault{}, noIndex{}, nil, nil, nil, nil),
		FolderService: service.NewFolderService(folders, n, f, vault{}, nil, nil, nil, nil),
	})
	return &Fixture{a, n, f, folders}
}
