package handler

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
)

// ListDeployments returns preview environments.
func (h *Handler) ListDeployments(c *gin.Context) {
	page, size := pageParams(c)
	q := h.DB.Model(&model.Deployment{})
	if pid := c.Query("project_id"); pid != "" {
		q = q.Where("project_id = ?", pid)
	}
	if status := c.Query("status"); status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	q.Count(&total)
	var items []model.Deployment
	q.Order("id desc").Offset((page - 1) * size).Limit(size).Find(&items)
	paged(c, items, total, page, size)
}

// GetDeployment returns one environment.
func (h *Handler) GetDeployment(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var dep model.Deployment
	if err := h.DB.First(&dep, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "部署不存在")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": dep})
}

// DestroyDeployment tears down the environment of one deployment.
func (h *Handler) DestroyDeployment(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var dep model.Deployment
	if err := h.DB.First(&dep, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "部署不存在")
		return
	}
	var project model.Project
	if err := h.DB.First(&project, dep.ProjectID).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}
	go h.Deployer.Destroy(backgroundContext(), &project, service.PREvent{Number: dep.PRNumber})
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"accepted": true}})
}

// ListEvents returns the audit trail.
func (h *Handler) ListEvents(c *gin.Context) {
	page, size := pageParams(c)
	q := h.DB.Model(&model.Event{})
	if pid := c.Query("project_id"); pid != "" {
		q = q.Where("project_id = ?", pid)
	}
	var total int64
	q.Count(&total)
	var items []model.Event
	q.Order("id desc").Offset((page - 1) * size).Limit(size).Find(&items)
	paged(c, items, total, page, size)
}

func parseUint(raw string) uint {
	v, _ := strconv.ParseUint(raw, 10, 64)
	return uint(v)
}
