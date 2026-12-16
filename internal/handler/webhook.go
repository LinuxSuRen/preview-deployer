package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
)

type pullRequestPayload struct {
	Action     string `json:"action"`
	Number     int    `json:"number"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	PullRequest struct {
		Number int `json:"number"`
		Head   struct {
			SHA  string `json:"sha"`
			Ref  string `json:"ref"`
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	} `json:"pull_request"`
}

// labelNames lists the label names carried by the pull request payload.
func (p pullRequestPayload) labelNames() []string {
	names := make([]string, 0, len(p.PullRequest.Labels))
	for _, label := range p.PullRequest.Labels {
		names = append(names, label.Name)
	}
	return names
}

// pushPayload is the subset of a GitHub push event we act on.
type pushPayload struct {
	Ref        string `json:"ref"`
	After      string `json:"after"`
	Deleted    bool   `json:"deleted"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// GitHubHook receives pull_request and push events. The project is resolved by
// repository full name, then the payload is authenticated with that project's
// own secret.
func (h *Handler) GitHubHook(c *gin.Context) {
	event := c.GetHeader("X-GitHub-Event")
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 4<<20))
	if err != nil {
		fail(c, http.StatusBadRequest, "read_body", "读取请求失败")
		return
	}
	var envelope struct {
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		fail(c, http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON")
		return
	}
	var project model.Project
	if err := h.DB.Where("repo_full_name = ?", envelope.Repository.FullName).First(&project).Error; err != nil {
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"ignored": "repository not watched"}})
		return
	}
	if !project.Enabled {
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"ignored": "project disabled"}})
		return
	}
	if !validSignature(project.WebhookSecret, body, c.GetHeader("X-Hub-Signature-256")) {
		fail(c, http.StatusUnauthorized, "bad_signature", "签名校验失败")
		return
	}
	switch event {
	case "ping":
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"pong": true}})
	case "pull_request":
		h.handlePullRequest(c, &project, body)
	case "push":
		h.handlePush(c, &project, body)
	default:
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"ignored": "event not handled"}})
	}
}

// handlePush deploys or recycles the environment of a watched branch.
func (h *Handler) handlePush(c *gin.Context, project *model.Project, body []byte) {
	var payload pushPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		fail(c, http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON")
		return
	}
	branch := strings.TrimPrefix(payload.Ref, "refs/heads/")
	if branch == payload.Ref || branch == "" {
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"ignored": "not a branch push"}})
		return
	}
	if !service.BranchConfigured(project.Branches, branch) {
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"ignored": "branch not watched"}})
		return
	}
	ev := service.PREvent{Action: "push", Branch: branch, HeadRef: branch, HeadSHA: payload.After,
		RepoFullName: project.RepoFullName}
	if payload.Deleted || strings.Trim(payload.After, "0") == "" {
		go h.Deployer.Destroy(backgroundContext(), project, ev, "分支已删除")
		logger.Info("branch deleted", "repo", project.RepoFullName, "branch", branch)
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"accepted": true}})
		return
	}
	go h.Deployer.Apply(backgroundContext(), project, ev)
	logger.Info("branch push handled", "repo", project.RepoFullName, "branch", branch,
		"sha", payload.After)
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"accepted": true}})
}

// handlePullRequest runs the pull request lifecycle for one project.
func (h *Handler) handlePullRequest(c *gin.Context, project *model.Project, body []byte) {
	var payload pullRequestPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		fail(c, http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON")
		return
	}
	ev := service.PREvent{
		Action: payload.Action, Number: payload.Number,
		HeadSHA: payload.PullRequest.Head.SHA, HeadRef: payload.PullRequest.Head.Ref,
		HeadRepo:     headRepoOf(project.RepoFullName, payload.PullRequest.Head.Repo.FullName),
		RepoFullName: project.RepoFullName,
	}
	switch payload.Action {
	case "opened", "reopened", "synchronize":
		// Label filtering is the throttle that keeps a busy repo from consuming
		// one VM per PR. Closed events are never filtered: they must always be
		// able to recycle an environment that already exists.
		if !service.LabelsSatisfied(project.Labels, payload.labelNames()) {
			logger.Info("pull request skipped: required labels missing",
				"repo", project.RepoFullName, "pr", payload.Number, "required", project.Labels)
			c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"ignored": "required labels missing"}})
			return
		}
		go h.Deployer.Apply(backgroundContext(), project, ev)
	case "closed":
		go h.Deployer.Destroy(backgroundContext(), project, ev, "PR 已关闭或合并")
	default:
		c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"ignored": "action not handled"}})
		return
	}
	logger.Info("pull request handled", "repo", project.RepoFullName, "action", payload.Action, "pr", payload.Number)
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"accepted": true}})
}

// headRepoOf keeps the head repository only for cross-repository (fork) pull
// requests; an empty value means "same repository as the project".
func headRepoOf(projectRepo, headRepo string) string {
	if headRepo == "" || strings.EqualFold(headRepo, projectRepo) {
		return ""
	}
	return headRepo
}

func validSignature(secret string, body []byte, header string) bool {
	if secret == "" || header == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(header))
}

// ListWebhookEndpoints returns outbound endpoints.
func (h *Handler) ListWebhookEndpoints(c *gin.Context) {
	var items []model.WebhookEndpoint
	h.DB.Order("id desc").Find(&items)
	c.JSON(http.StatusOK, gin.H{"data": items})
}

type webhookEndpointRequest struct {
	URL     string `json:"url" binding:"required,url"`
	Secret  string `json:"secret"`
	Events  string `json:"events"`
	Enabled *bool  `json:"enabled"`
}

// CreateWebhookEndpoint registers an outbound endpoint.
func (h *Handler) CreateWebhookEndpoint(c *gin.Context) {
	var req webhookEndpointRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请填写合法的回调地址")
		return
	}
	ep := model.WebhookEndpoint{URL: req.URL, Secret: req.Secret,
		Events: defaultStr(req.Events, "*"), Enabled: req.Enabled == nil || *req.Enabled}
	if err := h.DB.Create(&ep).Error; err != nil {
		fail(c, http.StatusInternalServerError, "create_failed", "创建失败，请稍后重试")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": ep})
}

// DeleteWebhookEndpoint removes an outbound endpoint.
func (h *Handler) DeleteWebhookEndpoint(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	h.DB.Delete(&model.WebhookEndpoint{}, id)
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true}})
}

// Healthz reports liveness.
func (h *Handler) Healthz(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Readyz reports readiness including the database.
func (h *Handler) Readyz(c *gin.Context) {
	sqlDB, err := h.DB.DB()
	if err != nil || sqlDB.Ping() != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ready"})
}
