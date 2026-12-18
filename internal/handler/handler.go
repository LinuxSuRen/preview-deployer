// Package handler contains the HTTP layer.
package handler

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
)

// Handler bundles the dependencies of every HTTP endpoint.
type Handler struct {
	DB       *gorm.DB
	Cfg      *config.Config
	Deployer *service.Deployer
	Events   *service.Events
	Poller   *service.Poller
	// Watcher feeds the SSE stream of deployment changes.
	Watcher *deploymentWatcher
	// OIDC is nil unless a portal login was configured.
	OIDC *service.OIDCProvider
}

// New builds the handler set.
func New(db *gorm.DB, cfg *config.Config, d *service.Deployer, e *service.Events, p *service.Poller) *Handler {
	return &Handler{DB: db, Cfg: cfg, Deployer: d, Events: e, Poller: p,
		Watcher: newDeploymentWatcher(db), OIDC: service.NewOIDCProvider(cfg)}
}

func fail(c *gin.Context, status int, code, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": msg, "code": code})
}

func pageParams(c *gin.Context) (int, int) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	size, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if size < 1 || size > 100 {
		size = 20
	}
	return page, size
}

func paged(c *gin.Context, data any, total int64, page, size int) {
	c.JSON(http.StatusOK, gin.H{"data": data, "total": total, "page": page, "page_size": size})
}

func idParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid_id", "参数不合法")
		return 0, false
	}
	return uint(id), true
}
