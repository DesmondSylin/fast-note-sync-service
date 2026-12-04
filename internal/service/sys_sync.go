package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
	"gorm.io/gorm"
	"os"
	"strings"
	"time"
)

type SysSync struct {
	Repository   domain.SystemFileRepository
	Blobs        *SysBlobStore
	UnitMaxSize  int64
	KeepVersions int
}
type SysManifest struct {
	VaultID    int64                   `json:"vault_id"`
	ProfileID  int64                   `json:"profile_id"`
	Category   string                  `json:"category"`
	UnitKey    string                  `json:"unit_key"`
	ConfigDir  string                  `json:"config_dir"`
	Event      string                  `json:"event"`
	ClientName string                  `json:"client_name"`
	Files      []domain.SysVersionFile `json:"files"`
}

func (s *SysSync) CreateProfile(ctx context.Context, uid, vaultID int64, name string) (*domain.SysProfile, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("profile name is required")
	}
	p := &domain.SysProfile{VaultID: vaultID, Name: name}
	err := s.Repository.CreateProfile(ctx, uid, p)
	return p, err
}
func (s *SysSync) RenameProfile(ctx context.Context, uid, vaultID, profileID int64, name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("profile name is required")
	}
	return s.Repository.RenameProfile(ctx, uid, vaultID, profileID, name)
}
func (s *SysSync) validate(m SysManifest) ([]string, error) {
	paths := make([]string, len(m.Files))
	hashes := make([]string, len(m.Files))
	var total int64
	for i, f := range m.Files {
		if f.Size < 0 || !sysBlobHashPattern.MatchString(f.BlobHash) {
			return nil, fmt.Errorf("invalid file metadata")
		}
		if f.Size > s.UnitMaxSize-total {
			return nil, fmt.Errorf("unit exceeds size limit")
		}
		total += f.Size
		paths[i] = f.RelPath
		hashes[i] = f.BlobHash
	}
	if err := systemsync.ValidateManifest(m.Category, m.UnitKey, m.ConfigDir, m.Event, paths); err != nil {
		return nil, err
	}
	return hashes, nil
}
func (s *SysSync) Prepare(ctx context.Context, uid int64, m SysManifest) ([]string, error) {
	hashes, err := s.validate(m)
	if err != nil {
		return nil, err
	}
	if _, err = s.Repository.GetProfile(ctx, uid, m.VaultID, m.ProfileID); err != nil {
		return nil, err
	}
	if m.Category == "other" {
		units, err := s.Repository.ListUnits(ctx, uid, m.VaultID, m.ProfileID, true)
		if err != nil {
			return nil, err
		}
		for _, unit := range units {
			if unit.Category == "other" && systemsync.OverlappingDirectories(m.UnitKey, unit.UnitKey) {
				return nil, fmt.Errorf("overlapping other directories: %s and %s", m.UnitKey, unit.UnitKey)
			}
		}
	}
	release := s.Blobs.Locks.Lock(uid, hashes)
	defer release()
	missing := []string{}
	existing := []string{}
	seen := map[string]bool{}
	for _, hash := range hashes {
		if seen[hash] {
			continue
		}
		seen[hash] = true
		_, err = s.Blobs.ReadLocked(ctx, uid, hash)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			missing = append(missing, hash)
		} else if err != nil {
			return nil, err
		} else {
			existing = append(existing, hash)
		}
	}
	if err = s.Repository.TouchBlobs(ctx, uid, existing, time.Now()); err != nil {
		return nil, err
	}
	return missing, nil
}
func (s *SysSync) Commit(ctx context.Context, uid int64, m SysManifest) (*domain.SysVersion, error) {
	hashes, err := s.validate(m)
	if err != nil {
		return nil, err
	}
	if _, err = s.Repository.GetProfile(ctx, uid, m.VaultID, m.ProfileID); err != nil {
		return nil, err
	}
	if m.Category == "other" {
		units, err := s.Repository.ListUnits(ctx, uid, m.VaultID, m.ProfileID, true)
		if err != nil {
			return nil, err
		}
		for _, unit := range units {
			if unit.Category == "other" && systemsync.OverlappingDirectories(m.UnitKey, unit.UnitKey) {
				return nil, fmt.Errorf("overlapping other directories: %s and %s", m.UnitKey, unit.UnitKey)
			}
		}
	}
	release := s.Blobs.Locks.Lock(uid, hashes)
	defer release()
	// Check metadata before opening the transaction while holding the same GC locks.
	// The transaction callback must not acquire a second database connection.
	metadata := make(map[string]int64, len(hashes))
	for _, hash := range hashes {
		blob, err := s.Repository.GetBlob(ctx, uid, hash)
		if err != nil {
			return nil, err
		}
		metadata[hash] = blob.Size
	}
	files := append([]domain.SysVersionFile(nil), m.Files...)
	version := &domain.SysVersion{Event: m.Event, ClientName: m.ClientName}
	verify := func() error {
		normalized := make([]systemsync.HashFile, len(files))
		var size int64
		for i := range files {
			file, err := s.Blobs.Path(uid, files[i].BlobHash)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			actual := int64(len(data))
			if actual != files[i].Size || actual != metadata[files[i].BlobHash] || systemsync.Hash(data) != files[i].BlobHash {
				return fmt.Errorf("declared size mismatch")
			}
			if actual > s.UnitMaxSize-size {
				return fmt.Errorf("unit exceeds size limit")
			}
			size += actual
			files[i].NormHash = systemsync.NormHash(files[i].RelPath, data)
			normalized[i] = systemsync.HashFile{RelPath: files[i].RelPath, NormHash: files[i].NormHash}
		}
		version.UnitHash = systemsync.UnitHash(normalized)
		version.Size = size
		return nil
	}
	if err = s.Repository.CommitVersion(ctx, uid, m.VaultID, m.ProfileID, m.Category, m.UnitKey, version, files, s.KeepVersions, verify); err != nil {
		return nil, err
	}
	return version, nil
}

// CollectBlobs rechecks candidates while holding the upload/commit lock.
func (s *SysSync) CollectBlobs(ctx context.Context, uid int64, cutoff time.Time) error {
	candidates, err := s.Repository.GCCandidates(ctx, uid, cutoff)
	if err != nil {
		return err
	}
	for _, blob := range candidates {
		err = func() error {
			release := s.Blobs.Locks.Lock(uid, []string{blob.Hash})
			defer release()
			removed, err := s.Repository.DeleteUnusedBlob(ctx, uid, blob.Hash, cutoff)
			if err != nil || !removed {
				return err
			}
			file, err := s.Blobs.Path(uid, blob.Hash)
			if err != nil {
				return err
			}
			return removeSysBlob(file)
		}()
		if err != nil {
			return err
		}
	}
	return nil
}

func removeSysBlob(file string) error {
	err := os.Remove(file)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (s *SysSync) ListProfiles(ctx context.Context, uid, vaultID int64) ([]domain.SysProfile, error) {
	return s.Repository.ListProfiles(ctx, uid, vaultID)
}
func (s *SysSync) DeleteProfile(ctx context.Context, uid, vaultID, profileID int64) error {
	return s.Repository.DeleteProfile(ctx, uid, vaultID, profileID)
}
func (s *SysSync) History(ctx context.Context, uid, vaultID, profileID int64, unitKey string, beforeID int64, limit int) ([]domain.SysVersion, error) {
	return s.Repository.ListVersions(ctx, uid, vaultID, profileID, unitKey, beforeID, limit)
}
func (s *SysSync) Manifest(ctx context.Context, uid, vaultID, versionID int64) (*domain.SysVersion, []domain.SysVersionFile, error) {
	version, err := s.Repository.GetVersion(ctx, uid, vaultID, versionID)
	if err != nil {
		return nil, nil, err
	}
	files, err := s.Repository.VersionFiles(ctx, uid, vaultID, versionID)
	return version, files, err
}
func (s *SysSync) HasHistoryHash(ctx context.Context, uid, vaultID, profileID int64, unitKey, hash string) (bool, error) {
	return s.Repository.HasHistoryHash(ctx, uid, vaultID, profileID, unitKey, hash)
}

func (s *SysSync) WriteBlob(ctx context.Context, uid int64, hash string, data []byte) error {
	return s.Blobs.Write(ctx, uid, hash, data)
}
func (s *SysSync) ReadBlob(ctx context.Context, uid int64, hash string) ([]byte, error) {
	release := s.Blobs.Locks.Lock(uid, []string{hash})
	defer release()
	return s.Blobs.ReadLocked(ctx, uid, hash)
}
