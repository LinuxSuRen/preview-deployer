package handler

import (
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
func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared&_pragma=busy_timeout(5000)"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.Deployment{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}
