// Package middleware provides authentication, authorization and CORS.
package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/pkg/auth"
)

const ctxUserKey = "current_user"

// Auth validates the bearer token and loads the current user.
type Auth struct {
	Secret string
	DB     *gorm.DB
}

// RequireAuth rejects unauthenticated requests.
func (a *Auth) RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			unauthorized(c, "请先登录")
			return
		}
		claims, err := auth.ParseToken(a.Secret, strings.TrimPrefix(header, "Bearer "))
		if err != nil {
			unauthorized(c, "登录状态已失效，请重新登录")
			return
		}
		var user model.User
		if err := a.DB.First(&user, claims.UserID).Error; err != nil {
			unauthorized(c, "登录状态已失效，请重新登录")
			return
		}
		c.Set(ctxUserKey, &user)
		c.Next()
	}
}

// RequireAdmin rejects non-admin users.
func (a *Auth) RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		u := CurrentUser(c)
		if u == nil || u.Role != model.RoleAdmin {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "需要管理员权限", "code": "forbidden"})
			return
		}
		c.Next()
	}
}

// CurrentUser returns the authenticated user set by RequireAuth.
func CurrentUser(c *gin.Context) *model.User {
	v, ok := c.Get(ctxUserKey)
	if !ok {
		return nil
	}
	u, _ := v.(*model.User)
	return u
}

// CORS allows the Vite dev server to call the API directly during development.
func CORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin != "" {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func unauthorized(c *gin.Context, msg string) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": msg, "code": "unauthorized"})
}
