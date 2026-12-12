package domain

import (
	"context"
	"errors"
	"time"
)

var ErrSysProfileNameExists = errors.New("system_profile_name_exists")

type SysProfile struct {
	ID        int64     `json:"id"`
	VaultID   int64     `json:"vault_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type SysUnit struct {
	Event    string `gorm:"->" json:"event"`
	UnitHash string `gorm:"->" json:"unit_hash"`
	Size     int64  `gorm:"->" json:"size"`

	ID               int64     `json:"id"`
	ProfileID        int64     `json:"profile_id"`
	Category         string    `json:"category"`
	UnitKey          string    `json:"unit_key"`
	CurrentVersionID *int64    `json:"current_version_id"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type SysVersion struct {
	FileCount         int64     `gorm:"->" json:"file_count"`
	ID                int64     `json:"id"`
	UnitID            int64     `json:"unit_id"`
	Event             string    `json:"event"`
	ReplacedVersionID *int64    `json:"replaced_version_id"`
	UnitHash          string    `json:"unit_hash"`
	Size              int64     `json:"size"`
	ClientName        string    `json:"client_name"`
	CreatedAt         time.Time `json:"created_at"`
}

type SysVersionFile struct {
	VersionID int64  `json:"version_id"`
	RelPath   string `json:"rel_path"`
	BlobHash  string `json:"blob_hash"`
	NormHash  string `json:"norm_hash"`
	Size      int64  `json:"size"`
	Mtime     int64  `json:"mtime"`
}

type SysBlob struct {
	UID            int64     `json:"uid"`
	Hash           string    `json:"hash"`
	Size           int64     `json:"size"`
	CreatedAt      time.Time `json:"created_at"`
	LastUploadedAt time.Time `json:"last_uploaded_at"`
}

// SystemFileRepository isolates each user and validates vault ownership.
type SystemFileRepository interface {
	ListProfiles(ctx context.Context, uid, vaultID int64) ([]SysProfile, error)
	CreateProfile(ctx context.Context, uid int64, profile *SysProfile) error
	RenameProfile(ctx context.Context, uid, vaultID, profileID int64, name string) error
	DeleteProfile(ctx context.Context, uid, vaultID, profileID int64) error
	GetProfile(ctx context.Context, uid, vaultID, profileID int64) (*SysProfile, error)
	ListUnits(ctx context.Context, uid, vaultID, profileID int64, includeDeleted bool) ([]SysUnit, error)
	GetVersion(ctx context.Context, uid, vaultID, versionID int64) (*SysVersion, error)
	VersionFiles(ctx context.Context, uid, vaultID, versionID int64) ([]SysVersionFile, error)
	ListVersions(ctx context.Context, uid, vaultID, profileID int64, unitKey string, beforeID int64, limit int) ([]SysVersion, error)
	HasHistoryHash(ctx context.Context, uid, vaultID, profileID int64, unitKey, hash string) (bool, error)
	CommitVersion(ctx context.Context, uid, vaultID, profileID int64, category, unitKey string, version *SysVersion, files []SysVersionFile, keep int, verify func() error) error
	GetBlob(ctx context.Context, uid int64, hash string) (*SysBlob, error)
	PutBlob(ctx context.Context, blob *SysBlob) error
	TouchBlobs(ctx context.Context, uid int64, hashes []string, now time.Time) error
	GCCandidates(ctx context.Context, uid int64, cutoff time.Time) ([]SysBlob, error)
	DeleteUnusedBlob(ctx context.Context, uid int64, hash string, cutoff time.Time) (bool, error)
}
