package handler

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
	"github.com/LinuxSuRen/preview-deployer/internal/middleware"
	"github.com/LinuxSuRen/preview-deployer/web"
)

// NewRouter wires every route.
func NewRouter(h *Handler, cfg *config.Config) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), middleware.CORS())

	r.GET("/healthz", h.Healthz)
	r.GET("/readyz", h.Readyz)
	r.POST("/hooks/github", h.GitHubHook)

	auth := &middleware.Auth{Secret: cfg.JWTSecret, DB: h.DB}
	api := r.Group("/api/v1")
	api.POST("/auth/login", h.Login)
	// Portal login (home-gate style): the identity provider is external, the
	// callback issues a normal local token.
	api.GET("/auth/oidc/status", h.OIDCStatus)
	api.GET("/auth/oidc/login", h.OIDCLogin)
	api.GET("/auth/oidc/callback", h.OIDCCallback)
	// The browser cannot set an Authorization header on a WebSocket handshake,
	// so the terminal authenticates itself from the token query parameter.
	api.GET("/deployments/:id/terminal", h.DeploymentTerminal)
	// Agents authenticate with the per-environment token issued by the control
	// plane, not with a user session.
	api.GET("/agent/binary", h.AgentBinary)
	// The browser cannot set headers on an EventSource, so the stream
	// authenticates from the token query parameter like the terminal does.
	api.GET("/deployments/stream", h.DeploymentStream)
	api.GET("/agents/:id/desired", h.AgentDesired)
	api.POST("/agents/:id/status", h.AgentStatus)
	api.GET("/agents/:id/source", h.AgentSource)

	authed := api.Group("", auth.RequireAuth())
	authed.GET("/auth/me", h.Me)
	authed.PUT("/auth/password", h.ChangePassword)
	authed.GET("/projects", h.ListProjects)
	authed.GET("/targets", h.ListTargets)
	authed.GET("/deployments", h.ListDeployments)
	authed.GET("/deployments/:id", h.GetDeployment)
	authed.POST("/deployments/:id/destroy", h.DestroyDeployment)
	authed.POST("/deployments/:id/redeploy", h.RedeployDeployment)
	authed.GET("/deployments/:id/key", h.DownloadDeploymentKey)
	authed.GET("/events", h.ListEvents)

	admin := authed.Group("", auth.RequireAdmin())
	admin.GET("/users", h.ListUsers)
	admin.POST("/users", h.CreateUser)
	admin.PUT("/users/:id", h.UpdateUser)
	admin.DELETE("/users/:id", h.DeleteUser)
	admin.POST("/targets", h.CreateTarget)
	admin.PUT("/targets/:id", h.UpdateTarget)
	admin.DELETE("/targets/:id", h.DeleteTarget)
	admin.POST("/projects", h.CreateProject)
	admin.PUT("/projects/:id", h.UpdateProject)
	admin.DELETE("/projects/:id", h.DeleteProject)
	admin.POST("/projects/:id/rotate-secret", h.RotateSecret)
	admin.GET("/webhook-endpoints", h.ListWebhookEndpoints)
	admin.POST("/webhook-endpoints", h.CreateWebhookEndpoint)
	admin.DELETE("/webhook-endpoints/:id", h.DeleteWebhookEndpoint)
	admin.GET("/settings", h.GetSettings)
	admin.PUT("/settings", h.UpdateSettings)
	admin.POST("/settings/poll-now", h.PollNow)
	admin.POST("/settings/proxy-test", h.TestOutboundProxy)
	admin.POST("/settings/oidc-test", h.TestOIDC)
	admin.GET("/settings/image-cache", h.ImageCacheDetails)

	// Serve the embedded SPA; unknown API paths must stay JSON.
	spa := web.Handler()
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") || strings.HasPrefix(c.Request.URL.Path, "/hooks/") {
			c.JSON(http.StatusNotFound, gin.H{"error": "接口不存在", "code": "not_found"})
			return
		}
		spa.ServeHTTP(c.Writer, c.Request)
	})

	return r
}

func backgroundContext() context.Context { return context.Background() }
