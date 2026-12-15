package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/middleware"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
	"github.com/LinuxSuRen/preview-deployer/pkg/auth"
)

type loginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// Login issues a JWT.
func (h *Handler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请填写账号和密码")
		return
	}
	var user model.User
	if err := h.DB.Where("username = ?", req.Username).First(&user).Error; err != nil {
		fail(c, http.StatusUnauthorized, "bad_credentials", "账号或密码不正确")
		return
	}
	if !auth.CheckPassword(user.PasswordHash, req.Password) {
		fail(c, http.StatusUnauthorized, "bad_credentials", "账号或密码不正确")
		return
	}
	token, err := auth.IssueToken(h.Cfg.JWTSecret, h.Cfg.JWTExpire, user.ID, user.Username, user.Role)
	if err != nil {
		fail(c, http.StatusInternalServerError, "token_failed", "登录失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"token": token, "user": user}})
}

// Me returns the current user.
func (h *Handler) Me(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"data": middleware.CurrentUser(c)})
}

type changePasswordRequest struct {
	OldPassword string `json:"old_password" binding:"required"`
	NewPassword string `json:"new_password" binding:"required,min=8"`
}

// ChangePassword updates the caller's password and retires the bootstrap file.
func (h *Handler) ChangePassword(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var req changePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "新密码至少 8 位")
		return
	}
	if !auth.CheckPassword(user.PasswordHash, req.OldPassword) {
		fail(c, http.StatusBadRequest, "bad_old_password", "当前密码不正确")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		fail(c, http.StatusInternalServerError, "hash_failed", "修改密码失败，请稍后重试")
		return
	}
	if err := h.DB.Model(user).Update("password_hash", hash).Error; err != nil {
		fail(c, http.StatusInternalServerError, "update_failed", "修改密码失败，请稍后重试")
		return
	}
	service.RemoveInitialPasswordFile(h.Cfg)
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"updated": true}})
}
