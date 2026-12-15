package service

import (
	"fmt"
	"os"
	"strings"

	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/pkg/auth"
)

// EnsureAdmin creates the first administrator exactly once. The password is
// random, printed once and written to a 0600 file; it is never a literal in the
// repository or in a log sink.
func EnsureAdmin(db *gorm.DB, cfg *config.Config) error {
	var count int64
	if err := db.Model(&model.User{}).Where("role = ?", model.RoleAdmin).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	password, err := auth.GenerateSecret(20)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	admin := model.User{Username: cfg.AdminUsername, Role: model.RoleAdmin, PasswordHash: hash}
	if err := db.Create(&admin).Error; err != nil {
		return err
	}
	path := cfg.InitialAdminPasswordFile()
	if err := os.WriteFile(path, []byte(password), 0o600); err != nil {
		logger.Warn("write initial password file failed", "err", err)
	}
	fmt.Printf(`====================================================
 初始管理员已创建
 账号：%s
 密码：%s
 请立即登录并修改密码；修改后密码文件将自动删除
 密码文件：%s
====================================================
`, admin.Username, password, path)
	return nil
}

// RemoveInitialPasswordFile deletes the one-time file after a password change.
func RemoveInitialPasswordFile(cfg *config.Config) {
	path := cfg.InitialAdminPasswordFile()
	if _, err := os.Stat(path); err == nil {
		if err := os.Remove(path); err != nil {
			logger.Warn("remove initial password file failed", "err", err)
		}
	}
}

// SanitizeName keeps libvirt names DNS/VM friendly.
func SanitizeName(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	for strings.Contains(out, "--") {
		out = strings.ReplaceAll(out, "--", "-")
	}
	return out
}
