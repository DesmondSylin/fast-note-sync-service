package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
)

type gcBarrierRepo struct {
	domain.SystemFileRepository
	candidates func()
	deleted    func()
}

func (r *gcBarrierRepo) GCCandidates(ctx context.Context, uid int64, cutoff time.Time) ([]domain.SysBlob, error) {
	rows, err := r.SystemFileRepository.GCCandidates(ctx, uid, cutoff)
	if r.candidates != nil {
		r.candidates()
	}
	return rows, err
}
func (r *gcBarrierRepo) DeleteUnusedBlob(ctx context.Context, uid int64, hash string, cutoff time.Time) (bool, error) {
	removed, err := r.SystemFileRepository.DeleteUnusedBlob(ctx, uid, hash, cutoff)
	if removed && r.deleted != nil {
		r.deleted()
	}
	return removed, err
}
func TestSysGCInterleavings(t *testing.T) {
	for _, scenario := range []string{"fresh", "referenced", "prepare", "commit", "commit-after-gc", "reupload", "delete-profile", "pruned"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			s := newSysTest(t)
			p, err := s.CreateProfile(ctx, 1, 10, "gc")
			if err != nil {
				t.Fatal(err)
			}
			raw := []byte("gc bytes")
			hash := systemsync.Hash(raw)
			if err = s.WriteBlob(ctx, 1, hash, raw); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-200 * 24 * time.Hour)
			cutoff := time.Now().Add(-90 * 24 * time.Hour)
			if scenario != "fresh" {
				if err = s.Repository.PutBlob(ctx, &domain.SysBlob{UID: 1, Hash: hash, Size: int64(len(raw)), CreatedAt: old, LastUploadedAt: old}); err != nil {
					t.Fatal(err)
				}
			}
			manifest := SysManifest{VaultID: 10, ProfileID: p.ID, Category: "snippets", UnitKey: "snippets/a.css", ConfigDir: ".obsidian", Event: "upload", Files: []domain.SysVersionFile{{RelPath: "a.css", BlobHash: hash, Size: int64(len(raw))}}}
			commit := func() {
				if _, err := s.Commit(ctx, 1, manifest); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "referenced" || scenario == "delete-profile" || scenario == "pruned" {
				commit()
			}
			if scenario == "delete-profile" {
				if err = s.DeleteProfile(ctx, 1, 10, p.ID); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "pruned" {
				for _, content := range []string{"new1", "new2"} {
					data := []byte(content)
					h := systemsync.Hash(data)
					if err = s.WriteBlob(ctx, 1, h, data); err != nil {
						t.Fatal(err)
					}
					m := manifest
					m.Files = []domain.SysVersionFile{{RelPath: "a.css", BlobHash: h, Size: int64(len(data))}}
					if _, err = s.Commit(ctx, 1, m); err != nil {
						t.Fatal(err)
					}
				}
			}
			underlying := s.Repository
			wrapped := &gcBarrierRepo{SystemFileRepository: underlying}
			s.Repository = wrapped
			if scenario == "prepare" {
				wrapped.candidates = func() {
					if _, err := s.Prepare(ctx, 1, manifest); err != nil {
						t.Fatal(err)
					}
				}
			}
			if scenario == "commit" {
				wrapped.candidates = commit
			}
			var uploaded chan error
			if scenario == "reupload" {
				uploaded = make(chan error, 1)
				wrapped.deleted = func() {
					started := make(chan struct{})
					go func() { close(started); uploaded <- s.WriteBlob(ctx, 1, hash, raw) }()
					<-started
					select {
					case err := <-uploaded:
						t.Fatalf("upload passed GC lock: %v", err)
					case <-time.After(20 * time.Millisecond):
					}
				}
			}
			if err = s.CollectBlobs(ctx, 1, cutoff); err != nil {
				t.Fatal(err)
			}
			if uploaded != nil {
				select {
				case err = <-uploaded:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("upload blocked")
				}
			}
			deleted := scenario == "delete-profile" || scenario == "pruned" || scenario == "commit-after-gc"
			file, _ := s.Blobs.Path(1, hash)
			_, statErr := os.Stat(file)
			if deleted {
				if !os.IsNotExist(statErr) {
					t.Fatal("old blob retained", statErr)
				}
				if _, err = underlying.GetBlob(ctx, 1, hash); err == nil {
					t.Fatal("metadata retained")
				}
			} else {
				data, err := s.ReadBlob(ctx, 1, hash)
				if err != nil || systemsync.Hash(data) != hash {
					t.Fatal("valid blob lost", err)
				}
			}
			if scenario == "commit-after-gc" {
				if _, err = s.Commit(ctx, 1, manifest); err == nil {
					t.Fatal("commit references removed blob")
				}
				units, err := underlying.ListUnits(ctx, 1, 10, p.ID, true)
				if err != nil || len(units) != 0 {
					t.Fatal("failed commit left references", units, err)
				}
			}
		})
	}
}
