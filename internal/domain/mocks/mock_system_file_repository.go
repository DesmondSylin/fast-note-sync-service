package mocks

import (
	"context"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/stretchr/testify/mock"
	"time"
)

type MockSystemFileRepository struct{ mock.Mock }

func (m *MockSystemFileRepository) ListProfiles(ctx context.Context, uid, vaultID int64) ([]domain.SysProfile, error) {
	a := m.Called(ctx, uid, vaultID)
	var value []domain.SysProfile
	if a.Get(0) != nil {
		value = a.Get(0).([]domain.SysProfile)
	}
	return value, a.Error(1)
}

func (m *MockSystemFileRepository) CreateProfile(ctx context.Context, uid int64, profile *domain.SysProfile) error {
	a := m.Called(ctx, uid, profile)
	return a.Error(0)
}

func (m *MockSystemFileRepository) RenameProfile(ctx context.Context, uid, vaultID, profileID int64, name string) error {
	a := m.Called(ctx, uid, vaultID, profileID, name)
	return a.Error(0)
}

func (m *MockSystemFileRepository) DeleteProfile(ctx context.Context, uid, vaultID, profileID int64) error {
	a := m.Called(ctx, uid, vaultID, profileID)
	return a.Error(0)
}

func (m *MockSystemFileRepository) GetProfile(ctx context.Context, uid, vaultID, profileID int64) (*domain.SysProfile, error) {
	a := m.Called(ctx, uid, vaultID, profileID)
	var value *domain.SysProfile
	if a.Get(0) != nil {
		value = a.Get(0).(*domain.SysProfile)
	}
	return value, a.Error(1)
}

func (m *MockSystemFileRepository) ListUnits(ctx context.Context, uid, vaultID, profileID int64, includeDeleted bool) ([]domain.SysUnit, error) {
	a := m.Called(ctx, uid, vaultID, profileID, includeDeleted)
	var value []domain.SysUnit
	if a.Get(0) != nil {
		value = a.Get(0).([]domain.SysUnit)
	}
	return value, a.Error(1)
}

func (m *MockSystemFileRepository) GetVersion(ctx context.Context, uid, vaultID, versionID int64) (*domain.SysVersion, error) {
	a := m.Called(ctx, uid, vaultID, versionID)
	var value *domain.SysVersion
	if a.Get(0) != nil {
		value = a.Get(0).(*domain.SysVersion)
	}
	return value, a.Error(1)
}

func (m *MockSystemFileRepository) VersionFiles(ctx context.Context, uid, vaultID, versionID int64) ([]domain.SysVersionFile, error) {
	a := m.Called(ctx, uid, vaultID, versionID)
	var value []domain.SysVersionFile
	if a.Get(0) != nil {
		value = a.Get(0).([]domain.SysVersionFile)
	}
	return value, a.Error(1)
}

func (m *MockSystemFileRepository) ListVersions(ctx context.Context, uid, vaultID, profileID int64, unitKey string, beforeID int64, limit int) ([]domain.SysVersion, error) {
	a := m.Called(ctx, uid, vaultID, profileID, unitKey, beforeID, limit)
	var value []domain.SysVersion
	if a.Get(0) != nil {
		value = a.Get(0).([]domain.SysVersion)
	}
	return value, a.Error(1)
}

func (m *MockSystemFileRepository) HasHistoryHash(ctx context.Context, uid, vaultID, profileID int64, unitKey, hash string) (bool, error) {
	a := m.Called(ctx, uid, vaultID, profileID, unitKey, hash)
	var value bool
	if a.Get(0) != nil {
		value = a.Get(0).(bool)
	}
	return value, a.Error(1)
}

func (m *MockSystemFileRepository) CommitVersion(ctx context.Context, uid, vaultID, profileID int64, category, unitKey string, version *domain.SysVersion, files []domain.SysVersionFile, keep int, verify func() error) error {
	a := m.Called(ctx, uid, vaultID, profileID, category, unitKey, version, files, keep, verify)
	return a.Error(0)
}

func (m *MockSystemFileRepository) GetBlob(ctx context.Context, uid int64, hash string) (*domain.SysBlob, error) {
	a := m.Called(ctx, uid, hash)
	var value *domain.SysBlob
	if a.Get(0) != nil {
		value = a.Get(0).(*domain.SysBlob)
	}
	return value, a.Error(1)
}

func (m *MockSystemFileRepository) PutBlob(ctx context.Context, blob *domain.SysBlob) error {
	a := m.Called(ctx, blob)
	return a.Error(0)
}

func (m *MockSystemFileRepository) TouchBlobs(ctx context.Context, uid int64, hashes []string, now time.Time) error {
	a := m.Called(ctx, uid, hashes, now)
	return a.Error(0)
}

func (m *MockSystemFileRepository) GCCandidates(ctx context.Context, uid int64, cutoff time.Time) ([]domain.SysBlob, error) {
	a := m.Called(ctx, uid, cutoff)
	var value []domain.SysBlob
	if a.Get(0) != nil {
		value = a.Get(0).([]domain.SysBlob)
	}
	return value, a.Error(1)
}

func (m *MockSystemFileRepository) DeleteUnusedBlob(ctx context.Context, uid int64, hash string, cutoff time.Time) (bool, error) {
	a := m.Called(ctx, uid, hash, cutoff)
	var value bool
	if a.Get(0) != nil {
		value = a.Get(0).(bool)
	}
	return value, a.Error(1)
}

var _ domain.SystemFileRepository = (*MockSystemFileRepository)(nil)
