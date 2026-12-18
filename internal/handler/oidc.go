package handler

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/pkg/auth"
)

// OIDCStatus tells the login page whether the portal login is available.
func (h *Handler) OIDCStatus(c *gin.Context) {
	if h.OIDC() == nil {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"enabled": false}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"enabled": true, "issuer": h.OIDC().Issuer}})
}

// OIDCLogin redirects the browser to the identity provider. The admin registers
// this deployment there (home-gate: DCR with a redirect URI) and pastes the
// issuer/client id/secret into OIDC_*; nothing else is shared.
func (h *Handler) OIDCLogin(c *gin.Context) {
	if h.OIDC() == nil {
		fail(c, http.StatusNotFound, "disabled", "未启用统一登录")
		return
	}
	next := sanitizeNext(c.Query("next"))
	redirectURL := h.oidcRedirectURL(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	target, err := h.OIDC().Begin(ctx, redirectURL, next)
	if err != nil {
		logger.Warn("oidc begin failed", "err", err)
		fail(c, http.StatusBadGateway, "oidc_unavailable", "无法连接身份提供方，请稍后重试")
		return
	}
	c.Redirect(http.StatusFound, target)
}

// OIDCCallback exchanges the code, provisions the user and hands a normal JWT to
// the SPA. The token travels in the URL fragment so it never reaches a server log.
func (h *Handler) OIDCCallback(c *gin.Context) {
	if h.OIDC() == nil {
		c.Redirect(http.StatusFound, "/login#error="+url.QueryEscape("未启用统一登录"))
		return
	}
	if errText := c.Query("error"); errText != "" {
		c.Redirect(http.StatusFound, "/login#error="+url.QueryEscape(errText))
		return
	}
	state, code := c.Query("state"), c.Query("code")
	if state == "" || code == "" {
		c.Redirect(http.StatusFound, "/login#error="+url.QueryEscape("缺少授权码"))
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	subject, username, email, groups, next, err := h.OIDC().Exchange(ctx, state, code, h.oidcRedirectURL(c))
	if err != nil {
		logger.Warn("oidc callback failed", "err", err)
		c.Redirect(http.StatusFound, "/login#error="+url.QueryEscape("登录失败，请稍后重试"))
		return
	}
	user, err := h.upsertOIDCUser(subject, username, email, h.OIDC().RoleForGroups(groups))
	if err != nil {
		logger.Warn("oidc user provisioning failed", "err", err)
		c.Redirect(http.StatusFound, "/login#error="+url.QueryEscape("账号不可用，请联系管理员"))
		return
	}
	token, err := auth.IssueToken(h.Cfg.JWTSecret, h.Cfg.JWTExpire, user.ID, user.Username, user.Role)
	if err != nil {
		c.Redirect(http.StatusFound, "/login#error="+url.QueryEscape("登录失败，请稍后重试"))
		return
	}
	target := "/#token=" + url.QueryEscape(token)
	if next != "" && next != "/" {
		target += "&next=" + url.QueryEscape(next)
	}
	c.Redirect(http.StatusFound, target)
}

// upsertOIDCUser maps a portal identity to a local account. An account created
// locally with the same name is adopted rather than duplicated.
func (h *Handler) upsertOIDCUser(subject, username, email, role string) (*model.User, error) {
	var user model.User
	err := h.DB.Where("oidc_subject = ?", subject).First(&user).Error
	if err != nil {
		name := sanitizeUsername(username)
		var byName model.User
		if h.DB.Where("username = ?", name).First(&byName).Error == nil {
			user = byName
			if user.OIDCSubject != "" && user.OIDCSubject != subject {
				return nil, errOIDCConflict
			}
			user.OIDCSubject = subject
		} else {
			user = model.User{Username: name, OIDCSubject: subject}
		}
	}
	user.Email = email
	if user.Role == "" || user.OIDCSubject == subject {
		// The portal is the source of truth for its users; local admins can still
		// be promoted, which group mapping reflects on the next login.
		user.Role = role
	}
	if err := h.DB.Save(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// oidcRedirectURL is the configured callback, or one derived from the request.
func (h *Handler) oidcRedirectURL(c *gin.Context) string {
	if h.Cfg.OIDCRedirectURL != "" {
		return h.Cfg.OIDCRedirectURL
	}
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	if proto := c.GetHeader("X-Forwarded-Proto"); proto != "" {
		scheme = proto
	}
	host := c.Request.Host
	if forwarded := c.GetHeader("X-Forwarded-Host"); forwarded != "" {
		host = forwarded
	}
	return scheme + "://" + host + "/api/v1/auth/oidc/callback"
}

// sanitizeNext keeps the post-login redirect local.
func sanitizeNext(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	return raw
}

// sanitizeUsername turns a provider name into something usable locally.
func sanitizeUsername(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "user"
	}
	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		out = "user"
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

// errOIDCConflict means the local account with this name belongs to another
// portal identity.
var errOIDCConflict = errors.New("该账号已绑定其他身份")

// oidcRedirectURLOf falls back to the value the registration must use.
func (h *Handler) oidcRedirectURLOf(configured string) string {
	if configured != "" {
		return configured
	}
	return "(未配置，将按请求地址自动推导，注册时请填 <本服务地址>/api/v1/auth/oidc/callback)"
}

// TestOIDC fetches the discovery document with the saved configuration.
func (h *Handler) TestOIDC(c *gin.Context) {
	provider := h.OIDC()
	if provider == nil {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": false, "error": "未启用统一登录（请先填写 Issuer 与 Client ID）"}})
		return
	}
	if err := provider.Ping(c.Request.Context()); err != nil {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": false, "error": "连接失败：" + err.Error()}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": true}})
}
