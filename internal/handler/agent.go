package handler

import (
	"crypto/subtle"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
)

// agentDeployment resolves the deployment an agent speaks for and verifies its
// per-environment token. Agents are addressed by VM name.
func (h *Handler) agentDeployment(c *gin.Context) *model.Deployment {
	var dep model.Deployment
	err := h.DB.Where("vm_name = ? AND destroyed_at IS NULL", c.Param("id")).Order("id desc").First(&dep).Error
	if err != nil {
		fail(c, http.StatusNotFound, "no_agent", "没有对应的预览环境")
		return nil
	}
	token := c.GetHeader("X-Agent-Token")
	if dep.AgentToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(dep.AgentToken)) != 1 {
		fail(c, http.StatusUnauthorized, "bad_agent_token", "agent 凭据无效")
		return nil
	}
	return &dep
}

// AgentDesired returns the state the agent should converge to.
func (h *Handler) AgentDesired(c *gin.Context) {
	dep := h.agentDeployment(c)
	if dep == nil {
		return
	}
	var project model.Project
	if err := h.DB.First(&project, dep.ProjectID).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}
	state, err := h.Deployer.DesiredState(&project, dep)
	if err != nil {
		fail(c, http.StatusConflict, "desired_failed", err.Error())
		return
	}
	now := time.Now()
	dep.AgentSeenAt = &now
	dep.AgentPhase = "polling"
	h.DB.Save(dep)
	c.JSON(http.StatusOK, gin.H{"data": state})
}

// AgentStatus records one status report from the agent.
func (h *Handler) AgentStatus(c *gin.Context) {
	dep := h.agentDeployment(c)
	if dep == nil {
		return
	}
	var report service.AgentReport
	if err := c.ShouldBindJSON(&report); err != nil {
		fail(c, http.StatusBadRequest, "bad_body", "上报内容不是合法 JSON")
		return
	}
	var project model.Project
	if err := h.DB.First(&project, dep.ProjectID).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}
	h.Deployer.ApplyAgentReport(&project, dep, report)
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": true}})
}

// AgentSource streams the compose file's directory to the agent so relative bind
// mounts and build contexts exist inside the VM.
func (h *Handler) AgentSource(c *gin.Context) {
	dep := h.agentDeployment(c)
	if dep == nil {
		return
	}
	var project model.Project
	if err := h.DB.First(&project, dep.ProjectID).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}
	raw, err := h.Deployer.SourceArchive(&project, dep)
	if err != nil {
		reason, transient := service.SourceErrorReason(err)
		logger.Warn("agent source request failed", "deployment", dep.ID, "transient", transient, "err", err)
		status := http.StatusBadGateway
		if !transient {
			status = http.StatusNotFound
		}
		fail(c, status, "source_failed", reason)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/gzip", raw)
}

// AgentBinary serves the agent executable. cloud-init downloads it, so the base
// image does not have to carry a copy.
func (h *Handler) AgentBinary(c *gin.Context) {
	raw, err := os.ReadFile(filepath.Join(h.Cfg.DataDir, "agent", "preview-agent"))
	if err != nil {
		fail(c, http.StatusNotFound, "no_binary", "服务端没有放置 agent 二进制")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "application/octet-stream", raw)
}
