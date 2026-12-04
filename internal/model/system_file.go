package model

import "github.com/haierkeys/fast-note-sync-service/pkg/timex"

const TableNameSysProfile = "sys_profile"

// SysProfile stores manual system-file sync metadata.
// SysProfile 保存手动系统文件同步元数据。
type SysProfile struct {
	ID        int64      `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	VaultID   int64      `gorm:"column:vault_id;uniqueIndex:idx_sys_profile_name,priority:1;not null" json:"vault_id"`
	Name      string     `gorm:"column:name;type:varchar(191);uniqueIndex:idx_sys_profile_name,priority:2;not null" json:"name"`
	CreatedAt timex.Time `gorm:"column:created_at;autoCreateTime:false" json:"created_at"`
	UpdatedAt timex.Time `gorm:"column:updated_at;autoUpdateTime:false" json:"updated_at"`
}

func (*SysProfile) TableName() string { return TableNameSysProfile }

const TableNameSysUnit = "sys_unit"

// SysUnit stores manual system-file sync metadata.
// SysUnit 保存手动系统文件同步元数据。
type SysUnit struct {
	ID               int64      `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	ProfileID        int64      `gorm:"column:profile_id;uniqueIndex:idx_sys_unit_key,priority:1;not null" json:"profile_id"`
	Category         string     `gorm:"column:category;type:varchar(32);not null" json:"category"`
	UnitKey          string     `gorm:"column:unit_key;type:varchar(512);uniqueIndex:idx_sys_unit_key,priority:2;not null" json:"unit_key"`
	CurrentVersionID *int64     `gorm:"column:current_version_id;" json:"current_version_id"`
	UpdatedAt        timex.Time `gorm:"column:updated_at;autoUpdateTime:false" json:"updated_at"`
}

func (*SysUnit) TableName() string { return TableNameSysUnit }

const TableNameSysVersion = "sys_version"

// SysVersion stores manual system-file sync metadata.
// SysVersion 保存手动系统文件同步元数据。
type SysVersion struct {
	ID                int64      `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	UnitID            int64      `gorm:"column:unit_id;index;not null" json:"unit_id"`
	Event             string     `gorm:"column:event;type:varchar(16);not null" json:"event"`
	ReplacedVersionID *int64     `gorm:"column:replaced_version_id;" json:"replaced_version_id"`
	UnitHash          string     `gorm:"column:unit_hash;type:varchar(64);index" json:"unit_hash"`
	Size              int64      `gorm:"column:size;not null" json:"size"`
	ClientName        string     `gorm:"column:client_name;type:varchar(255)" json:"client_name"`
	CreatedAt         timex.Time `gorm:"column:created_at;index;autoCreateTime:false" json:"created_at"`
}

func (*SysVersion) TableName() string { return TableNameSysVersion }

const TableNameSysVersionFile = "sys_version_file"

// SysVersionFile stores manual system-file sync metadata.
// SysVersionFile 保存手动系统文件同步元数据。
type SysVersionFile struct {
	VersionID int64  `gorm:"column:version_id;primaryKey;autoIncrement:false" json:"version_id"`
	RelPath   string `gorm:"column:rel_path;type:varchar(512);primaryKey" json:"rel_path"`
	BlobHash  string `gorm:"column:blob_hash;type:varchar(64);index;not null" json:"blob_hash"`
	NormHash  string `gorm:"column:norm_hash;type:varchar(64);not null" json:"norm_hash"`
	Size      int64  `gorm:"column:size;not null" json:"size"`
	Mtime     int64  `gorm:"column:mtime;not null" json:"mtime"`
}

func (*SysVersionFile) TableName() string { return TableNameSysVersionFile }

const TableNameSysBlob = "sys_blob"

// SysBlob stores manual system-file sync metadata.
// SysBlob 保存手动系统文件同步元数据。
type SysBlob struct {
	UID            int64      `gorm:"column:uid;primaryKey;autoIncrement:false" json:"uid"`
	Hash           string     `gorm:"column:hash;type:varchar(64);primaryKey" json:"hash"`
	Size           int64      `gorm:"column:size;not null" json:"size"`
	CreatedAt      timex.Time `gorm:"column:created_at;autoCreateTime:false" json:"created_at"`
	LastUploadedAt timex.Time `gorm:"column:last_uploaded_at;index;autoUpdateTime:false" json:"last_uploaded_at"`
}

func (*SysBlob) TableName() string { return TableNameSysBlob }
