package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/middleware"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/pkg/auth"
)

type createUserRequest struct {
	Username string `json:"username" binding:"required,min=3,max=64"`
	Password string `json:"password" binding:"required,min=8"`
	Role     string `json:"role" binding:"required,oneof=admin user"`
}

// ListUsers returns a page of users.
func (h *Handler) ListUsers(c *gin.Context) {
	page, size := pageParams(c)
	var users []model.User
	var total int64
	h.DB.Model(&model.User{}).Count(&total)
	h.DB.Order("id desc").Offset((page - 1) * size).Limit(size).Find(&users)
	paged(c, users, total, page, size)
}

// CreateUser adds an operator.
func (h *Handler) CreateUser(c *gin.Context) {
	var req createUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "账号至少 3 位，密码至少 8 位")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		fail(c, http.StatusInternalServerError, "hash_failed", "创建用户失败，请稍后重试")
		return
	}
	user := model.User{Username: req.Username, PasswordHash: hash, Role: req.Role}
	if err := h.DB.Create(&user).Error; err != nil {
		fail(c, http.StatusConflict, "duplicate_username", "该账号已存在")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": user})
}

type updateUserRequest struct {
	Role     string `json:"role" binding:"omitempty,oneof=admin user"`
	Password string `json:"password" binding:"omitempty,min=8"`
}

// UpdateUser changes role or password.
func (h *Handler) UpdateUser(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var req updateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "参数不合法")
		return
	}
	var user model.User
	if err := h.DB.First(&user, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	if req.Role != "" {
		user.Role = req.Role
	}
	if req.Password != "" {
		hash, err := auth.HashPassword(req.Password)
		if err != nil {
			fail(c, http.StatusInternalServerError, "hash_failed", "修改失败，请稍后重试")
			return
		}
		user.PasswordHash = hash
	}
	if err := h.DB.Save(&user).Error; err != nil {
		fail(c, http.StatusInternalServerError, "update_failed", "修改失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": user})
}

// DeleteUser removes an operator, refusing self-deletion.
func (h *Handler) DeleteUser(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	me := middleware.CurrentUser(c)
	if me != nil && me.ID == id {
		fail(c, http.StatusBadRequest, "self_delete", "不能删除当前登录账号")
		return
	}
	if err := h.DB.Delete(&model.User{}, id).Error; err != nil {
		fail(c, http.StatusInternalServerError, "delete_failed", "删除失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true}})
}
