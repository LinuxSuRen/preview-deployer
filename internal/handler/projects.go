package handler

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
	"github.com/LinuxSuRen/preview-deployer/pkg/auth"
)

type projectRequest struct {
	Name             string `json:"name" binding:"required"`
	RepoFullName     string `json:"repo_full_name" binding:"required"`
	TargetID         uint   `json:"target_id" binding:"required"`
	DeployMode       string `json:"deploy_mode"`
	ComposeFile      string `json:"compose_file"`
	ImageTagTemplate string `json:"image_tag_template"`
	DeployLatestTag  bool   `json:"deploy_latest_tag"`
	AppPort          int    `json:"app_port"`
	AppPath          string `json:"app_path"`
	ImageTagEnv      string `json:"image_tag_env"`
	HTTPProxy        string `json:"http_proxy"`
	NoProxy          string `json:"no_proxy"`
	RegistryHost     string `json:"registry_host"`
	RegistryUser     string `json:"registry_user"`
	RegistryPassword string `json:"registry_password"`
	Labels           string `json:"labels"`
	Branches         string `json:"branches"`
	PreviewPort      int    `json:"preview_port"`
	HealthPath       string `json:"health_path"`
	CPU              int    `json:"cpu"`
	MemoryMB         int    `json:"memory_mb"`
	DiskGB           int    `json:"disk_gb"`
	Enabled          *bool  `json:"enabled"`
}

// ListProjects returns watched repositories.
func (h *Handler) ListProjects(c *gin.Context) {
	page, size := pageParams(c)
	var items []model.Project
	var total int64
	h.DB.Model(&model.Project{}).Count(&total)
	h.DB.Order("id desc").Offset((page - 1) * size).Limit(size).Find(&items)
	markRegistryConfigured(items)
	paged(c, items, total, page, size)
}

// validEnvName reports whether a value can be used as a compose variable name.
func validEnvName(name string) bool {
	if name == "" {
		return true
	}
	for i, r := range name {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r == '_':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

// markRegistryConfigured fills the response flag without exposing the secret.
func markRegistryConfigured(projects []model.Project) {
	for i := range projects {
		projects[i].RegistryConfigured = projects[i].RegistryHost != "" && projects[i].RegistryPassword != ""
	}
}

// CreateProject starts watching a repository. The webhook secret is generated
// here so the endpoint is live as soon as the project exists.
func (h *Handler) CreateProject(c *gin.Context) {
	var req projectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请填写项目名称、仓库、目标与镜像地址")
		return
	}
	if !strings.Contains(req.RepoFullName, "/") {
		fail(c, http.StatusBadRequest, "invalid_repo", "仓库格式应为 owner/repo")
		return
	}
	secret, err := auth.GenerateSecret(32)
	if err != nil {
		fail(c, http.StatusInternalServerError, "secret_failed", "创建项目失败，请稍后重试")
		return
	}
	if !validEnvName(strings.TrimSpace(req.ImageTagEnv)) {
		fail(c, http.StatusBadRequest, "bad_env_name", "镜像 Tag 环境变量名只能是字母、数字和下划线，且不能以数字开头")
		return
	}
	sealed, err := service.SealSecret(h.Cfg.JWTSecret, req.RegistryPassword)
	if err != nil {
		fail(c, http.StatusBadRequest, "secret", "镜像仓库凭据无法保存")
		return
	}
	project := model.Project{
		Name: req.Name, RepoFullName: req.RepoFullName, WebhookSecret: secret,
		TargetID: req.TargetID, DeployMode: defaultStr(req.DeployMode, model.DeployModeCompose),
		ComposeFile:      defaultStr(req.ComposeFile, "docker-compose.yml"),
		ImageTagTemplate: defaultStr(req.ImageTagTemplate, "pr-{number}-{sha}"),
		DeployLatestTag:  req.DeployLatestTag,
		AppPort:          req.AppPort,
		AppPath:          strings.TrimSpace(req.AppPath),
		ImageTagEnv:      strings.TrimSpace(req.ImageTagEnv),
		HTTPProxy:        strings.TrimSpace(req.HTTPProxy),
		NoProxy:          strings.TrimSpace(req.NoProxy),
		RegistryHost:     strings.TrimSpace(req.RegistryHost),
		RegistryUser:     strings.TrimSpace(req.RegistryUser),
		RegistryPassword: sealed,
		Labels:           req.Labels,
		Branches:         req.Branches,
		PreviewPort:      defaultInt(req.PreviewPort, 8080),
		HealthPath:       defaultStr(req.HealthPath, "/healthz"),
		CPU:              defaultInt(req.CPU, 2),
		MemoryMB:         defaultInt(req.MemoryMB, 4096),
		DiskGB:           defaultInt(req.DiskGB, 40),
		Enabled:          req.Enabled == nil || *req.Enabled,
	}
	if err := h.DB.Create(&project).Error; err != nil {
		fail(c, http.StatusConflict, "duplicate_repo", "该仓库已被监听")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": project})
}

// UpdateProject changes project settings.
func (h *Handler) UpdateProject(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var project model.Project
	if err := h.DB.First(&project, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}
	var req projectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "参数不合法")
		return
	}
	project.Name = req.Name
	project.RepoFullName = req.RepoFullName
	project.TargetID = req.TargetID
	if req.DeployMode != "" {
		project.DeployMode = req.DeployMode
	}
	if req.ComposeFile != "" {
		project.ComposeFile = req.ComposeFile
	}
	// Credentials: host/user are replaced together with the (optional) password.
	// An empty host clears the whole credential set; an empty password keeps the
	// stored one so editing other fields never wipes the secret.
	if !validEnvName(strings.TrimSpace(req.ImageTagEnv)) {
		fail(c, http.StatusBadRequest, "bad_env_name", "镜像 Tag 环境变量名只能是字母、数字和下划线，且不能以数字开头")
		return
	}
	project.DeployLatestTag = req.DeployLatestTag
	// Assigned unconditionally so clearing them falls back to defaults.
	project.AppPort = req.AppPort
	project.AppPath = strings.TrimSpace(req.AppPath)
	project.ImageTagEnv = strings.TrimSpace(req.ImageTagEnv)
	project.HTTPProxy = strings.TrimSpace(req.HTTPProxy)
	project.NoProxy = strings.TrimSpace(req.NoProxy)
	project.RegistryHost = strings.TrimSpace(req.RegistryHost)
	project.RegistryUser = strings.TrimSpace(req.RegistryUser)
	if project.RegistryHost == "" {
		project.RegistryUser = ""
		project.RegistryPassword = ""
	} else if req.RegistryPassword != "" {
		if !validEnvName(strings.TrimSpace(req.ImageTagEnv)) {
			fail(c, http.StatusBadRequest, "bad_env_name", "镜像 Tag 环境变量名只能是字母、数字和下划线，且不能以数字开头")
			return
		}
		sealed, err := service.SealSecret(h.Cfg.JWTSecret, req.RegistryPassword)
		if err != nil {
			fail(c, http.StatusBadRequest, "secret", "镜像仓库凭据无法保存")
			return
		}
		project.RegistryPassword = sealed
	}
	if req.ImageTagTemplate != "" {
		project.ImageTagTemplate = req.ImageTagTemplate
	}
	// Assigned unconditionally so clearing the filter from the UI works.
	project.Labels = req.Labels
	project.Branches = req.Branches
	if req.PreviewPort > 0 {
		project.PreviewPort = req.PreviewPort
	}
	if req.HealthPath != "" {
		project.HealthPath = req.HealthPath
	}
	if req.CPU > 0 {
		project.CPU = req.CPU
	}
	if req.MemoryMB > 0 {
		project.MemoryMB = req.MemoryMB
	}
	if req.DiskGB > 0 {
		project.DiskGB = req.DiskGB
	}
	if req.Enabled != nil {
		project.Enabled = *req.Enabled
	}
	if err := h.DB.Save(&project).Error; err != nil {
		fail(c, http.StatusInternalServerError, "update_failed", "保存失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": project})
}

// RotateSecret regenerates the webhook secret.
func (h *Handler) RotateSecret(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var project model.Project
	if err := h.DB.First(&project, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}
	secret, err := auth.GenerateSecret(32)
	if err != nil {
		fail(c, http.StatusInternalServerError, "secret_failed", "生成失败，请稍后重试")
		return
	}
	project.WebhookSecret = secret
	if err := h.DB.Save(&project).Error; err != nil {
		fail(c, http.StatusInternalServerError, "update_failed", "保存失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": project})
}

// DeleteProject stops watching a repository.
func (h *Handler) DeleteProject(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var project model.Project
	if err := h.DB.First(&project, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}
	// Recycle the environments first: once the project row is gone nothing can
	// resolve its target any more, and the VMs would leak.
	h.Deployer.CleanupProject(backgroundContext(), &project)
	if err := h.DB.Delete(&model.Project{}, id).Error; err != nil {
		fail(c, http.StatusInternalServerError, "delete_failed", "删除失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true}})
}
