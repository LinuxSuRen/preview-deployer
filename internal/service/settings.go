package service

import (
	"time"

	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

// SettingPollInterval stores the reconcile interval as a Go duration string.
const SettingPollInterval = "poll_interval"

// GetSetting returns a persisted setting, or def when it was never stored.
func GetSetting(db *gorm.DB, key, def string) string {
	var s model.Setting
	if err := db.First(&s, "key = ?", key).Error; err != nil {
		return def
	}
	return s.Value
}

// SetSetting upserts a persisted setting.
func SetSetting(db *gorm.DB, key, value string) error {
	s := model.Setting{Key: key}
	return db.Where(model.Setting{Key: key}).Assign(model.Setting{Value: value}).FirstOrCreate(&s).Error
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
