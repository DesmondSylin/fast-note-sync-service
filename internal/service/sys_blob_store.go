package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
)

var sysBlobHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type SysBlobStore struct {
	Root       string
	Repository domain.SystemFileRepository
	Locks      *systemsync.BlobLocks
}

func (s *SysBlobStore) Path(uid int64, hash string) (string, error) {
	if uid <= 0 || !sysBlobHashPattern.MatchString(hash) {
		return "", fmt.Errorf("invalid blob identity")
	}
	return filepath.Join(s.Root, "vault", fmt.Sprintf("u_%d", uid), "blob", hash[:2], hash), nil
}

func (s *SysBlobStore) Write(ctx context.Context, uid int64, hash string, data []byte) error {
	destination, err := s.Path(uid, hash)
	if err != nil {
		return err
	}
	release := s.Locks.Lock(uid, []string{hash})
	defer release()
	if systemsync.Hash(data) != hash {
		return fmt.Errorf("blob hash mismatch")
	}
	if err = os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(destination), ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	if err = os.Rename(temp.Name(), destination); err != nil {
		return err
	}
	now := time.Now()
	return s.Repository.PutBlob(ctx, &domain.SysBlob{UID: uid, Hash: hash, Size: int64(len(data)), CreatedAt: now, LastUploadedAt: now})
}

// ReadLocked requires the caller to hold this blob's shared lock.
func (s *SysBlobStore) ReadLocked(ctx context.Context, uid int64, hash string) ([]byte, error) {
	file, err := s.Path(uid, hash)
	if err != nil {
		return nil, err
	}
	metadata, err := s.Repository.GetBlob(ctx, uid, hash)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != metadata.Size || systemsync.Hash(data) != hash {
		return nil, fmt.Errorf("corrupt blob %s", hash)
	}
	return data, nil
}
