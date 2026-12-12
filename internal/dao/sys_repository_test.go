package dao

import (
	"context"
	"errors"
	"fmt"
	"github.com/glebarez/sqlite"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"gorm.io/gorm"
	"testing"
	"time"
)

func TestSysRepository(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	ctx := context.Background()
	d := New(db, ctx)
	d.KeyDb["user_system_file_1"] = &dbEntry{db: db, lastUsed: time.Now()}
	r := NewSystemFileRepository(d)
	first := time.Now().Add(-time.Hour)
	blob := &domain.SysBlob{UID: 1, Hash: "same", Size: 5, CreatedAt: first, LastUploadedAt: first}
	if err = r.PutBlob(ctx, blob); err != nil {
		t.Fatal(err)
	}
	blob.LastUploadedAt = time.Now()
	if err = r.PutBlob(ctx, blob); err != nil {
		t.Fatal(err)
	}
	storedBlob, err := r.GetBlob(ctx, 1, "same")
	if err != nil || !storedBlob.LastUploadedAt.After(first) || !storedBlob.CreatedAt.Equal(first) {
		t.Fatal(storedBlob, err)
	}
	var blobCount int64
	if err = db.Table("sys_blob").Count(&blobCount).Error; err != nil || blobCount != 1 {
		t.Fatal(blobCount, err)
	}
	p := domain.SysProfile{VaultID: 10, Name: "desktop"}
	if err = r.CreateProfile(ctx, 1, &p); err != nil {
		t.Fatal(err)
	}
	duplicate := domain.SysProfile{VaultID: 10, Name: "desktop"}
	if err = r.CreateProfile(ctx, 1, &duplicate); !errors.Is(err, domain.ErrSysProfileNameExists) {
		t.Fatal("expected stable duplicate-name error", err)
	}
	second := domain.SysProfile{VaultID: 10, Name: "second"}
	if err = r.CreateProfile(ctx, 1, &second); err != nil {
		t.Fatal(err)
	}
	if err = r.RenameProfile(ctx, 1, 10, second.ID, "desktop"); !errors.Is(err, domain.ErrSysProfileNameExists) {
		t.Fatal("rename duplicate", err)
	}
	if err = r.RenameProfile(ctx, 1, 10, second.ID, "second"); err != nil {
		t.Fatal("rename self", err)
	}
	if err = r.DeleteProfile(ctx, 1, 10, second.ID); err != nil {
		t.Fatal(err)
	}
	other := domain.SysProfile{VaultID: 11, Name: "desktop"}
	if err = r.CreateProfile(ctx, 1, &other); err != nil {
		t.Fatal("same name in another vault", err)
	}
	if err = r.DeleteProfile(ctx, 1, 11, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = r.GetProfile(ctx, 1, 11, p.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("cross vault profile", err)
	}
	backup := domain.SysVersion{Event: "backup", UnitHash: "backup"}
	if err = r.CommitVersion(ctx, 1, 10, p.ID, "snippets", "snippets/a.css", &backup, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	rows, err := r.ListUnits(ctx, 1, 10, p.ID, false)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	rows, err = r.ListUnits(ctx, 1, 10, p.ID, true)
	if err != nil || len(rows) != 1 || rows[0].CurrentVersionID != nil {
		t.Fatal(rows, err)
	}
	upload := domain.SysVersion{Event: "upload", UnitHash: "uploaded"}
	files := []domain.SysVersionFile{{RelPath: "a.css", BlobHash: "blob", NormHash: "norm"}}
	if err = r.CommitVersion(ctx, 1, 10, p.ID, "snippets", "snippets/a.css", &upload, files, 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = r.GetVersion(ctx, 1, 11, upload.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("cross vault version", err)
	}
	if _, err = r.VersionFiles(ctx, 1, 11, upload.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("cross vault files", err)
	}
	history, err := r.ListVersions(ctx, 1, 10, p.ID, "snippets/a.css", 0, 1)
	if err != nil || len(history) != 1 || history[0].ID != upload.ID {
		t.Fatal(history, err)
	}
	history, err = r.ListVersions(ctx, 1, 10, p.ID, "snippets/a.css", upload.ID, 1)
	if err != nil || len(history) != 1 || history[0].ID != backup.ID {
		t.Fatal(history, err)
	}
	found, err := r.HasHistoryHash(ctx, 1, 10, p.ID, "snippets/a.css", "uploaded")
	if err != nil || !found {
		t.Fatal(found, err)
	}
	deleted := domain.SysVersion{Event: "delete"}
	if err = r.CommitVersion(ctx, 1, 10, p.ID, "snippets", "snippets/a.css", &deleted, nil, 1, nil); err != nil {
		t.Fatal(err)
	}
	rows, err = r.ListUnits(ctx, 1, 10, p.ID, false)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	rows, err = r.ListUnits(ctx, 1, 10, p.ID, true)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if err = r.RenameProfile(ctx, 1, 10, p.ID, "mobile"); err != nil {
		t.Fatal(err)
	}
	if err = r.DeleteProfile(ctx, 1, 10, p.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"sys_profile", "sys_unit", "sys_version", "sys_version_file"} {
		var count int64
		if err = db.Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatal(table, count, err)
		}
	}
}
