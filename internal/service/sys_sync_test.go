package service

import (
	"context"
	"fmt"
	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/dao"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
	"path/filepath"
	"testing"
)

func newSysTest(t *testing.T) *SysSync {
	t.Helper()
	root := t.TempDir()
	maxConnections := 1
	d := dao.New(nil, context.Background(), dao.WithConfig(&config.DatabaseConfig{Type: "sqlite", Path: filepath.Join(root, "db.sqlite3"), MaxOpenConns: &maxConnections}))
	repo := dao.NewSystemFileRepository(d)
	t.Cleanup(func() {
		if db := d.ResolveDB("user_system_file_1"); db != nil {
			sql, _ := db.DB()
			sql.Close()
		}
	})
	return &SysSync{Repository: repo, Blobs: &SysBlobStore{Root: root, Repository: repo, Locks: &systemsync.BlobLocks{}}, UnitMaxSize: 50 * 1024 * 1024, KeepVersions: 1}
}
func TestSysProfilesAndCommit(t *testing.T) {
	s := newSysTest(t)
	ctx := context.Background()
	p, err := s.CreateProfile(ctx, 1, 10, "desktop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateProfile(ctx, 1, 10, "desktop"); err == nil {
		t.Fatal("duplicate profile")
	}
	if _, err = s.CreateProfile(ctx, 1, 10, " "); err == nil {
		t.Fatal("blank name")
	}
	units, err := s.Repository.ListUnits(ctx, 1, 10, p.ID, true)
	if err != nil || len(units) != 0 {
		t.Fatal(units, err)
	}
	raw := []byte("a\r\n")
	hash := systemsync.Hash(raw)
	m := SysManifest{VaultID: 10, ProfileID: p.ID, Category: "snippets", UnitKey: "snippets/a.css", ConfigDir: ".obsidian", Event: "upload", Files: []domain.SysVersionFile{{RelPath: "a.css", BlobHash: hash, Size: int64(len(raw))}}}
	missing, err := s.Prepare(ctx, 1, m)
	if err != nil || len(missing) != 1 {
		t.Fatal(missing, err)
	}
	if _, err = s.Commit(ctx, 1, m); err == nil {
		t.Fatal("committed missing blob")
	}
	if err = s.Blobs.Write(ctx, 1, hash, raw); err != nil {
		t.Fatal(err)
	}
	upload, err := s.Commit(ctx, 1, m)
	if err != nil {
		t.Fatal(err)
	}
	m.Event = "backup"
	backup, err := s.Commit(ctx, 1, m)
	if err != nil {
		t.Fatal(err)
	}
	units, err = s.Repository.ListUnits(ctx, 1, 10, p.ID, false)
	if err != nil || len(units) != 1 || *units[0].CurrentVersionID != upload.ID {
		t.Fatal(units, err)
	}
	m.Event = "delete"
	m.Files = nil
	deleted, err := s.Commit(ctx, 1, m)
	if err != nil || deleted.ReplacedVersionID == nil || *deleted.ReplacedVersionID != upload.ID {
		t.Fatal(deleted, err)
	}
	history, err := s.Repository.ListVersions(ctx, 1, 10, p.ID, m.UnitKey, 0, 50)
	if err != nil || len(history) != 2 || history[0].ID != deleted.ID || history[1].ID != backup.ID {
		t.Fatal(history, err)
	}
	if _, err = s.Repository.GetVersion(ctx, 1, 10, upload.ID); err == nil {
		t.Fatal("old upload not pruned")
	}
	p2, err := s.CreateProfile(ctx, 1, 10, "mobile")
	if err != nil {
		t.Fatal(err)
	}
	m.ProfileID = p2.ID
	m.Event = "backup"
	m.Files = []domain.SysVersionFile{{RelPath: "a.css", BlobHash: hash, Size: 3}}
	missing, err = s.Prepare(ctx, 1, m)
	if err != nil || len(missing) != 0 {
		t.Fatal("dedup failed", missing, err)
	}
	if _, err = s.Commit(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	units, err = s.Repository.ListUnits(ctx, 1, 10, p2.ID, true)
	if err != nil || len(units) != 1 || units[0].CurrentVersionID != nil {
		t.Fatal(units, err)
	}
	backupUnitID := units[0].ID
	m.Event = "upload"
	if _, err = s.Commit(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	units, err = s.Repository.ListUnits(ctx, 1, 10, p2.ID, false)
	if err != nil || len(units) != 1 || units[0].ID != backupUnitID {
		t.Fatal("backup unit not reused", units, err)
	}
	m.Files[0].Size = 1
	if _, err = s.Commit(ctx, 1, m); err == nil {
		t.Fatal("accepted low size")
	}
	if err = s.RenameProfile(ctx, 1, 10, p2.ID, "renamed"); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteProfile(ctx, 1, 10, p.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteProfile(ctx, 1, 10, p2.ID); err != nil {
		t.Fatal(err)
	}
	profiles, err := s.ListProfiles(ctx, 1, 10)
	if err != nil || len(profiles) != 0 {
		t.Fatal(profiles, err)
	}
}

func TestSysHistoryAndRetention(t *testing.T) {
	for _, keep := range []int{0, 1} {
		t.Run(fmt.Sprint(keep), func(t *testing.T) {
			s := newSysTest(t)
			s.KeepVersions = keep
			ctx := context.Background()
			p, err := s.CreateProfile(ctx, 1, 10, "history")
			if err != nil {
				t.Fatal(err)
			}
			data := []byte("a")
			hash := systemsync.Hash(data)
			if err = s.Blobs.Write(ctx, 1, hash, data); err != nil {
				t.Fatal(err)
			}
			m := SysManifest{VaultID: 10, ProfileID: p.ID, Category: "snippets", UnitKey: "snippets/a.css", ConfigDir: ".obsidian", Event: "upload", Files: []domain.SysVersionFile{{RelPath: "a.css", BlobHash: hash, Size: 1}}}
			current, err := s.Commit(ctx, 1, m)
			if err != nil {
				t.Fatal(err)
			}
			m.Event = "backup"
			for range 3 {
				if _, err = s.Commit(ctx, 1, m); err != nil {
					t.Fatal(err)
				}
			}
			history, err := s.History(ctx, 1, 10, p.ID, m.UnitKey, 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			expected := 2
			if keep == 0 {
				expected = 4
			}
			if len(history) != expected {
				t.Fatal(history)
			}
			version, files, err := s.Manifest(ctx, 1, 10, current.ID)
			if err != nil || version.ID != current.ID || len(files) != 1 || version.FileCount != 1 {
				t.Fatal(version, files, err)
			}
			found, err := s.HasHistoryHash(ctx, 1, 10, p.ID, m.UnitKey, current.UnitHash)
			if err != nil || !found {
				t.Fatal(found, err)
			}
			if _, _, err = s.Manifest(ctx, 1, 11, current.ID); err == nil {
				t.Fatal("cross vault manifest")
			}
			page, err := s.History(ctx, 1, 10, p.ID, m.UnitKey, 0, 1)
			if err != nil || len(page) != 1 {
				t.Fatal(page, err)
			}
			next, err := s.History(ctx, 1, 10, p.ID, m.UnitKey, page[0].ID, 1)
			if err != nil || len(next) != 1 || next[0].ID >= page[0].ID {
				t.Fatal(next, err)
			}
		})
	}
}

func TestSysCommitLimitsAndConcurrent(t *testing.T) {
	s := newSysTest(t)
	s.KeepVersions = 0
	s.UnitMaxSize = 3
	ctx := context.Background()
	p, err := s.CreateProfile(ctx, 1, 10, "limits")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("ab")
	hash := systemsync.Hash(data)
	if err = s.Blobs.Write(ctx, 1, hash, data); err != nil {
		t.Fatal(err)
	}
	m := SysManifest{VaultID: 10, ProfileID: p.ID, Category: "plugins", UnitKey: "plugins/foo#data", ConfigDir: ".obsidian", Event: "upload", Files: []domain.SysVersionFile{{RelPath: "a.txt", BlobHash: hash, Size: 2}}}
	if _, err = s.Prepare(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	tooLarge := m
	tooLarge.Files = append(append([]domain.SysVersionFile{}, m.Files...), domain.SysVersionFile{RelPath: "b.txt", BlobHash: hash, Size: 2})
	if _, err = s.Commit(ctx, 1, tooLarge); err == nil {
		t.Fatal("duplicate blob paths bypassed limit")
	}
	results := make(chan *domain.SysVersion, 2)
	errors := make(chan error, 2)
	for range 2 {
		go func() { v, e := s.Commit(ctx, 1, m); results <- v; errors <- e }()
	}
	var newest int64
	for range 2 {
		v := <-results
		if e := <-errors; e != nil {
			t.Fatal(e)
		}
		if v.ID > newest {
			newest = v.ID
		}
	}
	units, err := s.Repository.ListUnits(ctx, 1, 10, p.ID, false)
	if err != nil || len(units) != 1 || *units[0].CurrentVersionID != newest {
		t.Fatal(units, err)
	}
}

func TestSysRejectOverlappingDirectories(t *testing.T) {
	s := newSysTest(t)
	ctx := context.Background()
	p, err := s.CreateProfile(ctx, 1, 10, "overlap")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("a")
	hash := systemsync.Hash(data)
	if err = s.Blobs.Write(ctx, 1, hash, data); err != nil {
		t.Fatal(err)
	}
	m := SysManifest{VaultID: 10, ProfileID: p.ID, Category: "other", UnitKey: "other/.tools", ConfigDir: ".obsidian", Event: "backup", Files: []domain.SysVersionFile{{RelPath: "a.txt", BlobHash: hash, Size: 1}}}
	if _, err = s.Commit(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	child := m
	child.UnitKey = "other/.tools/scripts"
	if _, err = s.Prepare(ctx, 1, child); err == nil {
		t.Fatal("prepare accepted overlap with backup")
	}
	if _, err = s.Commit(ctx, 1, child); err == nil {
		t.Fatal("commit accepted overlap with backup")
	}
	if err = s.Repository.CommitVersion(ctx, 1, 10, p.ID, "other", child.UnitKey, &domain.SysVersion{Event: "backup"}, nil, 1, nil); err == nil {
		t.Fatal("transaction accepted overlap")
	}
	m.Event = "delete"
	m.Files = nil
	if _, err = s.Commit(ctx, 1, m); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Prepare(ctx, 1, child); err == nil {
		t.Fatal("accepted overlap with deleted unit")
	}
	sibling := child
	sibling.UnitKey = "other/.tools-extra"
	if _, err = s.Commit(ctx, 1, sibling); err != nil {
		t.Fatal("rejected nonoverlapping sibling", err)
	}
}

func TestSysConcurrentOverlappingRoots(t *testing.T) {
	s := newSysTest(t)
	ctx := context.Background()
	p, err := s.CreateProfile(ctx, 1, 10, "concurrent-overlap")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte("a")
	hash := systemsync.Hash(raw)
	if err = s.WriteBlob(ctx, 1, hash, raw); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, key := range []string{"other/.tools", "other/.tools/scripts"} {
		go func(key string) {
			<-start
			_, err := s.Commit(ctx, 1, SysManifest{VaultID: 10, ProfileID: p.ID, Category: "other", UnitKey: key, ConfigDir: ".obsidian", Event: "upload", Files: []domain.SysVersionFile{{RelPath: "a.txt", BlobHash: hash, Size: 1}}})
			results <- err
		}(key)
	}
	close(start)
	success := 0
	for i := 0; i < 2; i++ {
		if <-results == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("expected exactly one commit, got %d", success)
	}
	units, err := s.Repository.ListUnits(ctx, 1, 10, p.ID, true)
	if err != nil || len(units) != 1 {
		t.Fatal(units, err)
	}
}
