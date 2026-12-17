// Package db owns the single data source: connection, migration and helpers.
package db

import (
	"fmt"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

// Open connects to SQLite and runs the migrations.
func Open(path string) (*gorm.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)", path)
	gdb, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Warn)})
	if err != nil {
		return nil, err
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		return nil, err
	}
	// SQLite allows a single writer; one connection avoids "database is locked".
	sqlDB.SetMaxOpenConns(1)

	if err := gdb.AutoMigrate(
		&model.User{}, &model.Target{}, &model.Project{},
		&model.Deployment{}, &model.Event{}, &model.WebhookEndpoint{},
		&model.Setting{},
	); err != nil {
		return nil, err
	}
	if err := migrateDeploymentRefs(gdb); err != nil {
		return nil, err
	}
	return gdb, nil
}

// migrateDeploymentRefs makes existing PR environments addressable by RefKey and
// replaces the old (project_id, pr_number) unique index: branch environments all
// share pr_number 0, so the old index would reject the second one.
func migrateDeploymentRefs(gdb *gorm.DB) error {
	steps := []string{
		`UPDATE deployments SET source = 'pr' WHERE source IS NULL OR source = ''`,
		`UPDATE deployments SET ref_key = 'pr:' || pr_number WHERE ref_key IS NULL OR ref_key = ''`,
		`DROP INDEX IF EXISTS idx_active`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_active_ref ON deployments(project_id, ref_key) WHERE destroyed_at IS NULL`,
		// Backfill the separated VM/app statuses for rows written before the split.
		`UPDATE deployments SET vm_status = CASE
			WHEN status = 'destroyed' THEN 'destroyed'
			WHEN status = 'provisioning' THEN 'creating'
			WHEN status IN ('healthy', 'deploying', 'failed') AND (vm_ip IS NOT NULL AND vm_ip != '') THEN 'running'
			WHEN status = 'failed' THEN 'failed'
			ELSE 'none' END
			WHERE vm_status IS NULL OR vm_status = ''`,
		`UPDATE deployments SET app_status = CASE
			WHEN status = 'destroyed' THEN 'removed'
			WHEN status = 'healthy' THEN 'healthy'
			WHEN status = 'failed' THEN 'failed'
			WHEN status IN ('provisioning', 'deploying') THEN 'pending'
			ELSE 'none' END
			WHERE app_status IS NULL OR app_status = ''`,
	}
	for _, step := range steps {
		if err := gdb.Exec(step).Error; err != nil {
			return fmt.Errorf("migrate deployments: %w", err)
		}
	}
	return nil
}
