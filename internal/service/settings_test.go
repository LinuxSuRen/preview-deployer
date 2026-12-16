package service

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return gdb
}

func TestSetSettingUpserts(t *testing.T) {
	gdb := testDB(t)
	if err := SetSetting(gdb, SettingPollInterval, "5m"); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if got := GetSetting(gdb, SettingPollInterval, "default"); got != "5m" {
		t.Fatalf("stored value = %q, want 5m", got)
	}
	if err := SetSetting(gdb, SettingPollInterval, "1h"); err != nil {
		t.Fatalf("second write: %v", err)
	}
	if got := GetSetting(gdb, SettingPollInterval, "default"); got != "1h" {
		t.Fatalf("updated value = %q, want 1h", got)
	}
}

// Clearing the interval is how an operator turns polling off from the UI, so an
// empty write must really replace the stored value.
func TestSetSettingClearsValue(t *testing.T) {
	gdb := testDB(t)
	if err := SetSetting(gdb, SettingPollInterval, "1h"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := SetSetting(gdb, SettingPollInterval, ""); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got := GetSetting(gdb, SettingPollInterval, "fallback"); got != "" {
		t.Fatalf("cleared value = %q, want empty", got)
	}
	if d := pollInterval(gdb, 30*time.Second); d != 0 {
		t.Fatalf("cleared interval must disable polling, got %v", d)
	}
}

func TestPollIntervalFallsBackToDefault(t *testing.T) {
	gdb := testDB(t)
	if d := pollInterval(gdb, 5*time.Minute); d != 5*time.Minute {
		t.Fatalf("missing setting must use the default, got %v", d)
	}
	if err := SetSetting(gdb, SettingPollInterval, "30s"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if d := pollInterval(gdb, 5*time.Minute); d != 30*time.Second {
		t.Fatalf("stored setting must win over the default, got %v", d)
	}
	if err := SetSetting(gdb, SettingPollInterval, "not-a-duration"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if d := pollInterval(gdb, 5*time.Minute); d != 0 {
		t.Fatalf("garbage must disable polling, got %v", d)
	}
}
