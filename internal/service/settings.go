package service

import (
	"time"

	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

// SettingPollInterval stores the reconcile interval as a Go duration string.
const SettingPollInterval = "poll_interval"

// SettingImageCacheEnabled decides whether VMs point their docker daemon at the
// host's pull-through registry.
const SettingImageCacheEnabled = "image_cache_enabled"

// ImageCacheEnabled reports whether the shared image cache is on.
func ImageCacheEnabled(db *gorm.DB) bool {
	return GetSetting(db, SettingImageCacheEnabled, "false") == "true"
}

// SettingReclaimOnFailure decides whether a failed deployment destroys its VM.
const SettingReclaimOnFailure = "reclaim_on_failure"

// ReclaimOnFailure reports whether a failed deployment must recycle its VM.
// Off by default: a failed VM stays around for debugging until opted in.
func ReclaimOnFailure(db *gorm.DB) bool {
	return GetSetting(db, SettingReclaimOnFailure, "false") == "true"
}

// GetSetting returns a persisted setting, or def when it was never stored.
func GetSetting(db *gorm.DB, key, def string) string {
	var s model.Setting
	if err := db.First(&s, "key = ?", key).Error; err != nil {
		return def
	}
	return s.Value
}

// SetSetting upserts a persisted setting. The update goes through a single
// column on purpose: GORM skips zero values in struct based updates, so
// Assign/Updates would silently keep the old value when the operator clears the
// setting (e.g. turning polling off by emptying the interval).
func SetSetting(db *gorm.DB, key, value string) error {
	res := db.Model(&model.Setting{}).Where("key = ?", key).Update("value", value)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}
	return db.Create(&model.Setting{Key: key, Value: value}).Error
}

// pollInterval resolves the effective interval: the UI setting wins over the
// environment default. Anything unparseable or negative disables polling.
func pollInterval(db *gorm.DB, def time.Duration) time.Duration {
	raw := GetSetting(db, SettingPollInterval, def.String())
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 0
	}
	return d
}
