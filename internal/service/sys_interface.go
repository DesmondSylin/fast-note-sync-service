package service

import (
	"context"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"time"
)

type SystemFileService interface {
	WriteBlob(ctx context.Context, uid int64, hash string, data []byte) error
	ReadBlob(ctx context.Context, uid int64, hash string) ([]byte, error)
	CreateProfile(ctx context.Context, uid, vaultID int64, name string) (*domain.SysProfile, error)
	RenameProfile(ctx context.Context, uid, vaultID, profileID int64, name string) error
	Prepare(ctx context.Context, uid int64, m SysManifest) ([]string, error)
	Commit(ctx context.Context, uid int64, m SysManifest) (*domain.SysVersion, error)
	CollectBlobs(ctx context.Context, uid int64, cutoff time.Time) error
	ListProfiles(ctx context.Context, uid, vaultID int64) ([]domain.SysProfile, error)
	DeleteProfile(ctx context.Context, uid, vaultID, profileID int64) error
	History(ctx context.Context, uid, vaultID, profileID int64, unitKey string, beforeID int64, limit int) ([]domain.SysVersion, error)
	Manifest(ctx context.Context, uid, vaultID, versionID int64) (*domain.SysVersion, []domain.SysVersionFile, error)
	HasHistoryHash(ctx context.Context, uid, vaultID, profileID int64, unitKey, hash string) (bool, error)
}

var _ SystemFileService = (*SysSync)(nil)
