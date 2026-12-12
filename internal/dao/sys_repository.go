package dao

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	"github.com/haierkeys/fast-note-sync-service/internal/model"
	"github.com/haierkeys/fast-note-sync-service/pkg/systemsync"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type systemFileRepository struct {
	dao         *Dao
	initMu      sync.Mutex
	initialized map[int64]bool
	commits     sync.Mutex
}

func NewSystemFileRepository(d *Dao) domain.SystemFileRepository {
	return &systemFileRepository{dao: d, initialized: map[int64]bool{}}
}
func (r *systemFileRepository) GetKey(uid int64) string {
	return fmt.Sprintf("user_system_file_%d", uid)
}

var sysModels = []string{"SysProfile", "SysUnit", "SysVersion", "SysVersionFile", "SysBlob"}

func init() {
	for _, name := range sysModels {
		RegisterModel(ModelConfig{Name: name, RepoFactory: func(d *Dao) daoDBCustomKey { return NewSystemFileRepository(d).(daoDBCustomKey) }})
	}
}
func (r *systemFileRepository) db(ctx context.Context, uid int64) *gorm.DB {
	r.initMu.Lock()
	defer r.initMu.Unlock()
	db := r.dao.ResolveDB(r.GetKey(uid))
	if !r.initialized[uid] {
		var migrationError error
		r.dao.QueryWithOnceInit(func(g *gorm.DB) {
			for _, name := range sysModels {
				if err := model.AutoMigrate(g, name); err != nil {
					migrationError = err
					break
				}
			}
		}, r.GetKey(uid)+"#system", r.GetKey(uid))
		if migrationError != nil {
			r.dao.onceKeys.Delete(r.GetKey(uid) + "#system@" + r.GetKey(uid))
			result := db.WithContext(ctx)
			result.AddError(migrationError)
			return result
		}
		r.initialized[uid] = true
	}
	return db.WithContext(ctx)
}
func (r *systemFileRepository) ListProfiles(ctx context.Context, uid, vaultID int64) ([]domain.SysProfile, error) {
	var rows []domain.SysProfile
	err := r.db(ctx, uid).Table("sys_profile").Where("vault_id = ?", vaultID).Order("id").Find(&rows).Error
	return rows, err
}
func (r *systemFileRepository) GetProfile(ctx context.Context, uid, vaultID, profileID int64) (*domain.SysProfile, error) {
	var row domain.SysProfile
	err := r.db(ctx, uid).Table("sys_profile").Where("vault_id = ? AND id = ?", vaultID, profileID).Take(&row).Error
	return &row, err
}
func (r *systemFileRepository) CreateProfile(ctx context.Context, uid int64, p *domain.SysProfile) error {
	p.CreatedAt = time.Now()
	p.UpdatedAt = p.CreatedAt
	err := r.db(ctx, uid).Table("sys_profile").Create(p).Error
	return r.profileNameError(ctx, uid, p.VaultID, 0, p.Name, err)
}

// Query with the database's own collation after a failed write, including races.
// Do not expose dialect-specific UNIQUE errors to clients.
func (r *systemFileRepository) profileNameError(ctx context.Context, uid, vaultID, exceptID int64, name string, writeErr error) error {
	if writeErr == nil {
		return nil
	}
	var count int64
	err := r.db(ctx, uid).Table("sys_profile").Where("vault_id = ? AND name = ? AND id <> ?", vaultID, name, exceptID).Count(&count).Error
	if err == nil && count > 0 {
		return domain.ErrSysProfileNameExists
	}
	return writeErr
}
func (r *systemFileRepository) RenameProfile(ctx context.Context, uid, vaultID, profileID int64, name string) error {
	result := r.db(ctx, uid).Table("sys_profile").Where("vault_id = ? AND id = ?", vaultID, profileID).Updates(map[string]any{"name": name, "updated_at": time.Now()})
	if result.Error != nil {
		return r.profileNameError(ctx, uid, vaultID, profileID, name, result.Error)
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
func (r *systemFileRepository) DeleteProfile(ctx context.Context, uid, vaultID, profileID int64) error {
	r.commits.Lock()
	defer r.commits.Unlock()
	return r.db(ctx, uid).Transaction(func(tx *gorm.DB) error {
		var p model.SysProfile
		if err := tx.Where("id = ? AND vault_id = ?", profileID, vaultID).Take(&p).Error; err != nil {
			return err
		}
		units := tx.Model(&model.SysUnit{}).Select("id").Where("profile_id = ?", profileID)
		versions := tx.Model(&model.SysVersion{}).Select("id").Where("unit_id IN (?)", units)
		if err := tx.Where("version_id IN (?)", versions).Delete(&model.SysVersionFile{}).Error; err != nil {
			return err
		}
		if err := tx.Where("unit_id IN (?)", units).Delete(&model.SysVersion{}).Error; err != nil {
			return err
		}
		if err := tx.Where("profile_id = ?", profileID).Delete(&model.SysUnit{}).Error; err != nil {
			return err
		}
		return tx.Delete(&p).Error
	})
}
func (r *systemFileRepository) ListUnits(ctx context.Context, uid, vaultID, profileID int64, includeDeleted bool) ([]domain.SysUnit, error) {
	if _, err := r.GetProfile(ctx, uid, vaultID, profileID); err != nil {
		return nil, err
	}
	q := r.db(ctx, uid).Table("sys_unit").Where("profile_id = ?", profileID)
	if !includeDeleted {
		q = q.Where("current_version_id IN (?)", r.db(ctx, uid).Table("sys_version").Select("id").Where("event = ?", "upload"))
	}
	var rows []domain.SysUnit
	err := q.Select("sys_unit.*, (SELECT event FROM sys_version WHERE id = sys_unit.current_version_id) AS event, (SELECT unit_hash FROM sys_version WHERE id = sys_unit.current_version_id) AS unit_hash, (SELECT size FROM sys_version WHERE id = sys_unit.current_version_id) AS size").Order("unit_key").Find(&rows).Error
	return rows, err
}
func (r *systemFileRepository) GetVersion(ctx context.Context, uid, vaultID, versionID int64) (*domain.SysVersion, error) {
	var row domain.SysVersion
	err := r.db(ctx, uid).Table("sys_version AS v").Select("v.*, (SELECT COUNT(*) FROM sys_version_file f WHERE f.version_id = v.id) AS file_count").Joins("JOIN sys_unit u ON u.id = v.unit_id JOIN sys_profile p ON p.id = u.profile_id").Where("p.vault_id = ? AND v.id = ?", vaultID, versionID).Take(&row).Error
	return &row, err
}
func (r *systemFileRepository) VersionFiles(ctx context.Context, uid, vaultID, versionID int64) ([]domain.SysVersionFile, error) {
	if _, err := r.GetVersion(ctx, uid, vaultID, versionID); err != nil {
		return nil, err
	}
	var rows []domain.SysVersionFile
	err := r.db(ctx, uid).Table("sys_version_file").Where("version_id = ?", versionID).Order("rel_path").Find(&rows).Error
	return rows, err
}
func (r *systemFileRepository) ListVersions(ctx context.Context, uid, vaultID, profileID int64, unitKey string, beforeID int64, limit int) ([]domain.SysVersion, error) {
	if _, err := r.GetProfile(ctx, uid, vaultID, profileID); err != nil {
		return nil, err
	}
	q := r.db(ctx, uid).Table("sys_version AS v").Select("v.*, (SELECT COUNT(*) FROM sys_version_file f WHERE f.version_id = v.id) AS file_count").Joins("JOIN sys_unit u ON u.id = v.unit_id").Where("u.profile_id = ? AND u.unit_key = ?", profileID, unitKey)
	if beforeID > 0 {
		q = q.Where("v.id < ?", beforeID)
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	var rows []domain.SysVersion
	err := q.Order("v.id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}
func (r *systemFileRepository) HasHistoryHash(ctx context.Context, uid, vaultID, profileID int64, unitKey, hash string) (bool, error) {
	if _, err := r.GetProfile(ctx, uid, vaultID, profileID); err != nil {
		return false, err
	}
	var count int64
	err := r.db(ctx, uid).Table("sys_version AS v").Joins("JOIN sys_unit u ON u.id = v.unit_id").Where("u.profile_id = ? AND u.unit_key = ? AND v.unit_hash = ?", profileID, unitKey, hash).Count(&count).Error
	return count > 0, err
}
func (r *systemFileRepository) CommitVersion(ctx context.Context, uid, vaultID, profileID int64, category, unitKey string, version *domain.SysVersion, files []domain.SysVersionFile, keep int, verify func() error) error {
	r.commits.Lock()
	defer r.commits.Unlock()
	return r.db(ctx, uid).Transaction(func(tx *gorm.DB) error {
		var profile model.SysProfile
		if err := tx.Where("id = ? AND vault_id = ?", profileID, vaultID).Take(&profile).Error; err != nil {
			return err
		}
		if category == "other" {
			var siblings []domain.SysUnit
			if err := tx.Table("sys_unit").Where("profile_id = ? AND category = ?", profileID, "other").Find(&siblings).Error; err != nil {
				return err
			}
			for _, sibling := range siblings {
				if systemsync.OverlappingDirectories(unitKey, sibling.UnitKey) {
					return fmt.Errorf("overlapping other directories: %s and %s", unitKey, sibling.UnitKey)
				}
			}
		}
		if verify != nil {
			if err := verify(); err != nil {
				return err
			}
		}
		unit := domain.SysUnit{ProfileID: profileID, Category: category, UnitKey: unitKey, UpdatedAt: time.Now()}
		if err := tx.Table("sys_unit").Clauses(clause.OnConflict{DoNothing: true}).Create(&unit).Error; err != nil {
			return err
		}
		if err := tx.Table("sys_unit").Where("profile_id = ? AND unit_key = ?", profileID, unitKey).Take(&unit).Error; err != nil {
			return err
		}
		version.ID = 0
		version.UnitID = unit.ID
		version.CreatedAt = time.Now()
		version.ReplacedVersionID = nil
		if version.Event != "backup" {
			version.ReplacedVersionID = unit.CurrentVersionID
		}
		if err := tx.Table("sys_version").Create(version).Error; err != nil {
			return err
		}
		for i := range files {
			files[i].VersionID = version.ID
		}
		if len(files) > 0 {
			if err := tx.Table("sys_version_file").Create(&files).Error; err != nil {
				return err
			}
		}
		if version.Event != "backup" {
			unit.CurrentVersionID = &version.ID
			if err := tx.Table("sys_unit").Where("id = ?", unit.ID).Updates(map[string]any{"current_version_id": version.ID, "updated_at": version.CreatedAt}).Error; err != nil {
				return err
			}
		}
		if keep > 0 {
			q := tx.Table("sys_version").Where("unit_id = ?", unit.ID)
			if unit.CurrentVersionID != nil {
				q = q.Where("id <> ?", *unit.CurrentVersionID)
			}
			var ids []int64
			if err := q.Order("id DESC").Offset(keep).Pluck("id", &ids).Error; err != nil {
				return err
			}
			if len(ids) > 0 {
				if err := tx.Where("version_id IN ?", ids).Delete(&model.SysVersionFile{}).Error; err != nil {
					return err
				}
				if err := tx.Where("id IN ?", ids).Delete(&model.SysVersion{}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}
func (r *systemFileRepository) GetBlob(ctx context.Context, uid int64, hash string) (*domain.SysBlob, error) {
	var row domain.SysBlob
	err := r.db(ctx, uid).Table("sys_blob").Where("uid = ? AND hash = ?", uid, hash).Take(&row).Error
	return &row, err
}
func (r *systemFileRepository) PutBlob(ctx context.Context, blob *domain.SysBlob) error {
	return r.db(ctx, blob.UID).Table("sys_blob").Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "uid"}, {Name: "hash"}}, DoUpdates: clause.AssignmentColumns([]string{"size", "last_uploaded_at"})}).Create(blob).Error
}
func (r *systemFileRepository) TouchBlobs(ctx context.Context, uid int64, hashes []string, now time.Time) error {
	if len(hashes) == 0 {
		return nil
	}
	return r.db(ctx, uid).Table("sys_blob").Where("uid = ? AND hash IN ?", uid, hashes).Update("last_uploaded_at", now).Error
}
func (r *systemFileRepository) unused(ctx context.Context, uid int64, cutoff time.Time) *gorm.DB {
	return r.db(ctx, uid).Table("sys_blob").Where("uid = ? AND last_uploaded_at < ? AND NOT EXISTS (SELECT 1 FROM sys_version_file f WHERE f.blob_hash = sys_blob.hash)", uid, cutoff)
}
func (r *systemFileRepository) GCCandidates(ctx context.Context, uid int64, cutoff time.Time) ([]domain.SysBlob, error) {
	var rows []domain.SysBlob
	err := r.unused(ctx, uid, cutoff).Find(&rows).Error
	return rows, err
}
func (r *systemFileRepository) DeleteUnusedBlob(ctx context.Context, uid int64, hash string, cutoff time.Time) (bool, error) {
	result := r.unused(ctx, uid, cutoff).Where("hash = ?", hash).Delete(&model.SysBlob{})
	return result.RowsAffected > 0, result.Error
}

var _ domain.SystemFileRepository = (*systemFileRepository)(nil)
