package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
)

// minPollInterval keeps a typo from turning the poller into a GitHub API
// hammer: each pass lists PRs for every enabled project.
const minPollInterval = 30 * time.Second

type settingsRequest struct {
	OutboundProxy    *string `json:"outbound_proxy"`
	OutboundNoProxy  *string `json:"outbound_no_proxy"`
	PollInterval     *string `json:"poll_interval"`
	ReclaimOnFailure *bool   `json:"reclaim_on_failure"`
	ImageCache       *bool   `json:"image_cache_enabled"`
	OIDCIssuer       *string `json:"oidc_issuer"`
	OIDCClientID     *string `json:"oidc_client_id"`
	OIDCClientSecret *string `json:"oidc_client_secret"`
	OIDCRedirectURL  *string `json:"oidc_redirect_url"`
	OIDCAdminGroups  *string `json:"oidc_admin_groups"`
	OIDCDefaultRole  *string `json:"oidc_default_role"`
	OIDCInsecure     *bool   `json:"oidc_insecure_skip_verify"`
	OIDCCAPEM        *string `json:"oidc_ca_pem"`
}

// settingsPayload merges the poller state with the other runtime knobs.
func (h *Handler) settingsPayload(ctx context.Context) gin.H {
	st := h.Poller.Status()
	return gin.H{
		"poll_interval":             st.Interval,
		"poll_enabled":              st.Enabled,
		"poll_running":              st.Running,
		"poll_last_run":             st.LastRun,
		"poll_last_error":           st.LastError,
		"reclaim_on_failure":        service.ReclaimOnFailure(h.DB),
		"image_cache_enabled":       service.ImageCacheEnabled(h.DB),
		"image_cache_addr":          h.Cfg.ImageCacheAddr,
		"image_cache_mirror":        h.Deployer.ImageCacheMirror(),
		"image_cache_status":        h.Deployer.ImageCacheStatus(ctx),
		"outbound_proxy":            service.OutboundProxyHost(service.GetSetting(h.DB, service.SettingOutboundProxy, "")),
		"outbound_proxy_set":        service.GetSetting(h.DB, service.SettingOutboundProxy, "") != "",
		"outbound_no_proxy":         service.GetSetting(h.DB, service.SettingOutboundNoProxy, ""),
		"oidc_enabled":              h.OIDC() != nil,
		"oidc_issuer":               service.GetSetting(h.DB, service.SettingOIDCIssuer, h.Cfg.OIDCIssuer),
		"oidc_client_id":            service.GetSetting(h.DB, service.SettingOIDCClientID, h.Cfg.OIDCClientID),
		"oidc_redirect_url":         service.GetSetting(h.DB, service.SettingOIDCRedirectURL, h.Cfg.OIDCRedirectURL),
		"oidc_admin_groups":         service.GetSetting(h.DB, service.SettingOIDCAdminGroups, h.Cfg.OIDCAdminGroups),
		"oidc_default_role":         service.GetSetting(h.DB, service.SettingOIDCDefaultRole, h.Cfg.OIDCDefaultRole),
		"oidc_secret_set":           service.GetSetting(h.DB, service.SettingOIDCClientSecret, "") != "",
		"oidc_insecure_skip_verify": service.GetSetting(h.DB, service.SettingOIDCInsecure, service.BoolText(h.Cfg.OIDCInsecureSkipVerify)) == "true",
		"oidc_ca_pem":               service.GetSetting(h.DB, service.SettingOIDCCAPEM, h.Cfg.OIDCCAPEM),
	}
}

// GetSettings returns the runtime knobs plus the poller state.
func (h *Handler) GetSettings(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"data": h.settingsPayload(c.Request.Context())})
}

// ImageCacheDetails reports what the pull-through cache holds: uptime, disk
// usage and the repositories already fetched.
func (h *Handler) ImageCacheDetails(c *gin.Context) {
	if !service.ImageCacheEnabled(h.DB) {
		fail(c, http.StatusConflict, "disabled", "镜像缓存未启用")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	c.JSON(http.StatusOK, gin.H{"data": h.Deployer.ImageCacheDetails(ctx)})
}

// TestOutboundProxy checks the configured egress proxy with one small request.
func (h *Handler) TestOutboundProxy(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	status, took, err := h.Deployer.TestOutboundProxy(ctx)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{
			"ok": false, "ms": took.Milliseconds(), "error": "连接失败：" + err.Error(),
		}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"ok": status == http.StatusOK, "status": status, "ms": took.Milliseconds(),
	}})
}

// UpdateSettings persists runtime knobs. The poller re-reads the interval on
// every check, so a change applies without a restart.
func (h *Handler) UpdateSettings(c *gin.Context) {
	var req settingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid_body", "请求体不是合法 JSON")
		return
	}
	raw := ""
	if req.PollInterval != nil {
		raw = strings.TrimSpace(*req.PollInterval)
	}
	if req.PollInterval != nil && raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			fail(c, http.StatusBadRequest, "invalid_interval", "轮询间隔格式不合法，例如 30s、5m、1h，0 表示关闭")
			return
		}
		if d < 0 || (d > 0 && d < minPollInterval) {
			fail(c, http.StatusBadRequest, "invalid_interval", "轮询间隔不能小于 30s")
			return
		}
	}
	if req.PollInterval != nil {
		if err := service.SetSetting(h.DB, service.SettingPollInterval, raw); err != nil {
			fail(c, http.StatusInternalServerError, "save_failed", "保存设置失败，请稍后重试")
			return
		}
	}
	if req.ReclaimOnFailure != nil {
		value := "false"
		if *req.ReclaimOnFailure {
			value = "true"
		}
		if err := service.SetSetting(h.DB, service.SettingReclaimOnFailure, value); err != nil {
			fail(c, http.StatusInternalServerError, "save_failed", "保存设置失败，请稍后重试")
			return
		}
	}
	if req.OIDCIssuer != nil || req.OIDCClientID != nil || req.OIDCClientSecret != nil ||
		req.OIDCRedirectURL != nil || req.OIDCAdminGroups != nil || req.OIDCDefaultRole != nil ||
		req.OIDCInsecure != nil || req.OIDCCAPEM != nil {
		value := func(p *string, fallback string) string {
			if p == nil {
				return fallback
			}
			return *p
		}
		oidcInsecure := service.GetSetting(h.DB, service.SettingOIDCInsecure, service.BoolText(h.Cfg.OIDCInsecureSkipVerify)) == "true"
		if req.OIDCInsecure != nil {
			oidcInsecure = *req.OIDCInsecure
		}
		caPEM := service.GetSetting(h.DB, service.SettingOIDCCAPEM, h.Cfg.OIDCCAPEM)
		if req.OIDCCAPEM != nil {
			caPEM = *req.OIDCCAPEM
		}
		err := service.SaveOIDCSettings(h.DB, h.Cfg.JWTSecret,
			value(req.OIDCIssuer, service.GetSetting(h.DB, service.SettingOIDCIssuer, h.Cfg.OIDCIssuer)),
			value(req.OIDCClientID, service.GetSetting(h.DB, service.SettingOIDCClientID, h.Cfg.OIDCClientID)),
			value(req.OIDCClientSecret, ""),
			value(req.OIDCRedirectURL, service.GetSetting(h.DB, service.SettingOIDCRedirectURL, h.Cfg.OIDCRedirectURL)),
			value(req.OIDCAdminGroups, service.GetSetting(h.DB, service.SettingOIDCAdminGroups, h.Cfg.OIDCAdminGroups)),
			value(req.OIDCDefaultRole, service.GetSetting(h.DB, service.SettingOIDCDefaultRole, h.Cfg.OIDCDefaultRole)),
			oidcInsecure, caPEM,
		)
		if err != nil {
			fail(c, http.StatusInternalServerError, "save_failed", "保存统一登录配置失败，请稍后重试")
			return
		}
		// An explicitly empty secret clears the stored one; omitting the field keeps
		// it, so re-saving the form cannot wipe the secret by accident.
		if req.OIDCClientSecret != nil && strings.TrimSpace(*req.OIDCClientSecret) == "" {
			if err := service.SetSetting(h.DB, service.SettingOIDCClientSecret, ""); err != nil {
				fail(c, http.StatusInternalServerError, "save_failed", "保存统一登录配置失败，请稍后重试")
				return
			}
		}
		// Applies immediately: the login page and the callbacks read the new
		// provider on the next request.
		h.ReloadOIDC()
	}
	if req.OutboundProxy != nil {
		raw := *req.OutboundProxy
		noProxy := ""
		if req.OutboundNoProxy != nil {
			noProxy = *req.OutboundNoProxy
		}
		if err := service.SaveOutboundProxy(h.DB, raw, noProxy); err != nil {
			fail(c, http.StatusBadRequest, "invalid_proxy", err.Error())
			return
		}
	}
	if req.ImageCache != nil {
		value := "false"
		if *req.ImageCache {
			// Turn the cache on only when it really runs: a VM pointed at a dead
			// mirror fails every pull.
			if err := h.Deployer.EnsureImageCache(c.Request.Context()); err != nil {
				logger.Warn("start image cache failed", "err", err)
				fail(c, http.StatusBadGateway, "image_cache_failed", "镜像缓存启动失败："+err.Error())
				return
			}
			value = "true"
		} else {
			if err := h.Deployer.StopImageCache(c.Request.Context()); err != nil {
				logger.Warn("stop image cache failed", "err", err)
			}
		}
		if err := service.SetSetting(h.DB, service.SettingImageCacheEnabled, value); err != nil {
			fail(c, http.StatusInternalServerError, "save_failed", "保存设置失败，请稍后重试")
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": h.settingsPayload(c.Request.Context())})
}

// PollNow runs one reconcile pass in the background, for operators who do not
// want to wait for the next interval.
func (h *Handler) PollNow(c *gin.Context) {
	go func() {
		if err := h.Poller.RunOnce(context.Background()); err != nil {
			logger.Warn("manual poll failed", "err", err)
		}
	}()
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"started": true}})
}
