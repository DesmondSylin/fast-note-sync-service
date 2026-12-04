package mocks

import (
	"context"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	"github.com/stretchr/testify/mock"
	"time"
)

type MockSystemFileService struct{ mock.Mock }

func (mockService *MockSystemFileService) CreateProfile(ctx context.Context, uid, vaultID int64, name string) (*domain.SysProfile, error) {
	a := mockService.Called(ctx, uid, vaultID, name)
	var value0 *domain.SysProfile
	if a.Get(0) != nil {
		value0 = a.Get(0).(*domain.SysProfile)
	}
	return value0, a.Error(1)
}
func (mockService *MockSystemFileService) RenameProfile(ctx context.Context, uid, vaultID, profileID int64, name string) error {
	a := mockService.Called(ctx, uid, vaultID, profileID, name)
	return a.Error(0)
}
func (mockService *MockSystemFileService) Prepare(ctx context.Context, uid int64, m service.SysManifest) ([]string, error) {
	a := mockService.Called(ctx, uid, m)
	var value0 []string
	if a.Get(0) != nil {
		value0 = a.Get(0).([]string)
	}
	return value0, a.Error(1)
}
func (mockService *MockSystemFileService) Commit(ctx context.Context, uid int64, m service.SysManifest) (*domain.SysVersion, error) {
	a := mockService.Called(ctx, uid, m)
	var value0 *domain.SysVersion
	if a.Get(0) != nil {
		value0 = a.Get(0).(*domain.SysVersion)
	}
	return value0, a.Error(1)
}
func (mockService *MockSystemFileService) CollectBlobs(ctx context.Context, uid int64, cutoff time.Time) error {
	a := mockService.Called(ctx, uid, cutoff)
	return a.Error(0)
}
func (mockService *MockSystemFileService) ListProfiles(ctx context.Context, uid, vaultID int64) ([]domain.SysProfile, error) {
	a := mockService.Called(ctx, uid, vaultID)
	var value0 []domain.SysProfile
	if a.Get(0) != nil {
		value0 = a.Get(0).([]domain.SysProfile)
	}
	return value0, a.Error(1)
}
func (mockService *MockSystemFileService) DeleteProfile(ctx context.Context, uid, vaultID, profileID int64) error {
	a := mockService.Called(ctx, uid, vaultID, profileID)
	return a.Error(0)
}
func (mockService *MockSystemFileService) History(ctx context.Context, uid, vaultID, profileID int64, unitKey string, beforeID int64, limit int) ([]domain.SysVersion, error) {
	a := mockService.Called(ctx, uid, vaultID, profileID, unitKey, beforeID, limit)
	var value0 []domain.SysVersion
	if a.Get(0) != nil {
		value0 = a.Get(0).([]domain.SysVersion)
	}
	return value0, a.Error(1)
}
func (mockService *MockSystemFileService) Manifest(ctx context.Context, uid, vaultID, versionID int64) (*domain.SysVersion, []domain.SysVersionFile, error) {
	a := mockService.Called(ctx, uid, vaultID, versionID)
	var value0 *domain.SysVersion
	if a.Get(0) != nil {
		value0 = a.Get(0).(*domain.SysVersion)
	}
	var value1 []domain.SysVersionFile
	if a.Get(1) != nil {
		value1 = a.Get(1).([]domain.SysVersionFile)
	}
	return value0, value1, a.Error(2)
}
func (mockService *MockSystemFileService) HasHistoryHash(ctx context.Context, uid, vaultID, profileID int64, unitKey, hash string) (bool, error) {
	a := mockService.Called(ctx, uid, vaultID, profileID, unitKey, hash)
	var value0 bool
	if a.Get(0) != nil {
		value0 = a.Get(0).(bool)
	}
	return value0, a.Error(1)
}

var _ service.SystemFileService = (*MockSystemFileService)(nil)

func (mockService *MockSystemFileService) WriteBlob(ctx context.Context, uid int64, hash string, data []byte) error {
	return mockService.Called(ctx, uid, hash, data).Error(0)
}
func (mockService *MockSystemFileService) ReadBlob(ctx context.Context, uid int64, hash string) ([]byte, error) {
	a := mockService.Called(ctx, uid, hash)
	var data []byte
	if a.Get(0) != nil {
		data = a.Get(0).([]byte)
	}
	return data, a.Error(1)
}
