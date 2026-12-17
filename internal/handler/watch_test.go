package handler

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

func TestDeploymentSignatureChangesWithState(t *testing.T) {
	db := testDB(t)
	before := deploymentSignature(db)

	dep := model.Deployment{ProjectID: 1, PRNumber: 7, Status: model.StatusProvisioning,
		VMStatus: model.VMStatusCreating, AppStatus: model.AppStatusPending, RefKey: "pr:7"}
	if err := db.Create(&dep).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	afterCreate := deploymentSignature(db)
	if afterCreate == before {
		t.Fatal("inserting a deployment must change the signature")
	}

	dep.Status = model.StatusHealthy
	dep.AppStatus = model.AppStatusHealthy
	if err := db.Save(&dep).Error; err != nil {
		t.Fatalf("save: %v", err)
	}
	if deploymentSignature(db) == afterCreate {
		t.Fatal("a status change must change the signature")
	}
}

// testDB opens an in-memory database with the deployment table.
var testDBCounter atomic.Int64

// testDB opens an isolated in-memory database. The name must be unique per test:
// a shared cache would leak rows from one test into the next.
func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	name := fmt.Sprintf("file:test-%d?mode=memory&cache=shared&_pragma=busy_timeout(5000)", testDBCounter.Add(1))
	db, err := gorm.Open(sqlite.Open(name), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.Deployment{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestValidEnvName(t *testing.T) {
	cases := map[string]bool{
		"":             true,
		"IMAGE_TAG":    true,
		"_PRIVATE":     true,
		"TAG2":         true,
		"2TAG":         false,
		"IMAGE-TAG":    false,
		"IMAGE TAG":    false,
		"TAG;rm -rf /": false,
	}
	for name, want := range cases {
		if got := validEnvName(name); got != want {
			t.Fatalf("validEnvName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestDeploymentStatusFilters(t *testing.T) {
	db := testDB(t)
	rows := []model.Deployment{
		{ProjectID: 1, PRNumber: 1, RefKey: "pr:1", Status: model.StatusFailed,
			VMStatus: model.VMStatusRunning, AppStatus: model.AppStatusFailed},
		{ProjectID: 1, PRNumber: 2, RefKey: "pr:2", Status: model.StatusFailed,
			VMStatus: model.VMStatusFailed, AppStatus: model.AppStatusFailed},
		{ProjectID: 1, PRNumber: 3, RefKey: "pr:3", Status: model.StatusHealthy,
			VMStatus: model.VMStatusRunning, AppStatus: model.AppStatusHealthy},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatalf("create: %v", err)
		}
	}

	var running []model.Deployment
	db.Where("vm_status = ?", model.VMStatusRunning).Find(&running)
	if len(running) != 2 {
		t.Fatalf("vm_status=running matched %d rows", len(running))
	}

	var healthy []model.Deployment
	db.Where("app_status = ?", model.AppStatusHealthy).Find(&healthy)
	if len(healthy) != 1 || healthy[0].PRNumber != 3 {
		t.Fatalf("app_status=healthy matched %v", healthy)
	}

	var combo []model.Deployment
	db.Where("vm_status = ? AND app_status = ?", model.VMStatusRunning, model.AppStatusFailed).Find(&combo)
	if len(combo) != 1 || combo[0].PRNumber != 1 {
		t.Fatalf("combined filter matched %v", combo)
	}
}
