package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

type targetRequest struct {
	Name         string `json:"name" binding:"required"`
	Kind         string `json:"kind"`
	Host         string `json:"host" binding:"required"`
	SSHUser      string `json:"ssh_user"`
	SSHPort      int    `json:"ssh_port"`
	SSHKeyPath   string `json:"ssh_key_path"`
	BaseImage    string `json:"base_image" binding:"required"`
	Network      string `json:"network"`
	FirmwareCode string `json:"firmware_code"`
	FirmwareVars string `json:"firmware_vars"`
	WorkDir      string `json:"work_dir"`
	Enabled      *bool  `json:"enabled"`
}

// ListTargets returns all VM providers.
func (h *Handler) ListTargets(c *gin.Context) {
	page, size := pageParams(c)
	var items []model.Target
	var total int64
	h.DB.Model(&model.Target{}).Count(&total)
	h.DB.Order("id desc").Offset((page - 1) * size).Limit(size).Find(&items)
	paged(c, items, total, page, size)
}

// CreateTarget registers a VM provider.
func (h *Handler) CreateTarget(c *gin.Context) {
	var req targetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请填写名称、主机和基础镜像路径")
		return
	}
	target := model.Target{
		Name: req.Name, Kind: defaultStr(req.Kind, "libvirt"), Host: req.Host,
		SSHUser: defaultStr(req.SSHUser, "deploy"), SSHPort: defaultInt(req.SSHPort, 22),
		SSHKeyPath: req.SSHKeyPath, BaseImage: req.BaseImage,
		Network:      defaultStr(req.Network, "default"),
		FirmwareCode: req.FirmwareCode, FirmwareVars: req.FirmwareVars,
		WorkDir: defaultStr(req.WorkDir, "/home/deploy/preview-deployer"),
		Enabled: req.Enabled == nil || *req.Enabled,
	}
	if err := h.DB.Create(&target).Error; err != nil {
		fail(c, http.StatusInternalServerError, "create_failed", "创建目标失败，请稍后重试")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": target})
}

// UpdateTarget changes an existing provider.
func (h *Handler) UpdateTarget(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var target model.Target
	if err := h.DB.First(&target, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "目标不存在")
		return
	}
	var req targetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "参数不合法")
		return
	}
	target.Name = req.Name
	target.Host = req.Host
	if req.Kind != "" {
		target.Kind = req.Kind
	}
	if req.SSHUser != "" {
		target.SSHUser = req.SSHUser
	}
	if req.SSHPort > 0 {
		target.SSHPort = req.SSHPort
	}
	target.SSHKeyPath = req.SSHKeyPath
	target.BaseImage = req.BaseImage
	if req.Network != "" {
		target.Network = req.Network
	}
	target.FirmwareCode = req.FirmwareCode
	target.FirmwareVars = req.FirmwareVars
	if req.WorkDir != "" {
		target.WorkDir = req.WorkDir
	}
	if req.Enabled != nil {
		target.Enabled = *req.Enabled
	}
	if err := h.DB.Save(&target).Error; err != nil {
		fail(c, http.StatusInternalServerError, "update_failed", "保存失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": target})
}

// DeleteTarget removes a provider.
func (h *Handler) DeleteTarget(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var used int64
	h.DB.Model(&model.Project{}).Where("target_id = ?", id).Count(&used)
	if used > 0 {
		fail(c, http.StatusConflict, "target_in_use", "还有项目在使用该目标，无法删除")
		return
	}
	if err := h.DB.Delete(&model.Target{}, id).Error; err != nil {
		fail(c, http.StatusInternalServerError, "delete_failed", "删除失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true}})
}

func defaultStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func defaultInt(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}
