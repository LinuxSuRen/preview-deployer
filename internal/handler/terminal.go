package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/middleware"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
	"github.com/LinuxSuRen/preview-deployer/pkg/auth"
)

// upgrader accepts the WebSocket upgrade for the terminal. Origin is not the
// gate here: the request must carry a valid JWT (see terminalUser).
var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

// DownloadDeploymentKey serves the private key of one environment as a file.
func (h *Handler) DownloadDeploymentKey(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var dep model.Deployment
	if err := h.DB.First(&dep, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "部署不存在")
		return
	}
	if dep.SSHKeyPath == "" || dep.Status == model.StatusDestroyed {
		fail(c, http.StatusNotFound, "key_gone", "该环境没有可下载的私钥（已回收或尚未生成）")
		return
	}
	raw, err := os.ReadFile(dep.SSHKeyPath)
	if err != nil {
		fail(c, http.StatusNotFound, "key_gone", "私钥文件不存在，环境可能已被回收")
		return
	}
	if user := middleware.CurrentUser(c); user != nil {
		logger.Info("deployment key downloaded", "deployment", dep.ID,
			"pr", dep.PRNumber, "vm", dep.VMName, "user", user.Username)
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.key"`, dep.VMName))
	c.Data(http.StatusOK, "application/octet-stream", raw)
}

// DeploymentTerminal bridges a WebSocket to an interactive shell inside the VM.
// The browser cannot set an Authorization header on a WebSocket, so the JWT is
// passed as a query parameter.
func (h *Handler) DeploymentTerminal(c *gin.Context) {
	user := h.terminalUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录", "code": "unauthorized"})
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	var dep model.Deployment
	if err := h.DB.First(&dep, id).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "部署不存在")
		return
	}
	if dep.SSHKeyPath == "" || dep.Status == model.StatusDestroyed {
		fail(c, http.StatusConflict, "no_shell", "该环境没有可登录的虚拟机")
		return
	}
	if !service.TerminalReady(&dep) {
		fail(c, http.StatusConflict, "not_ready", "虚拟机还没就绪（仍在创建或安装），请等部署结束后再打开终端")
		return
	}
	var project model.Project
	if err := h.DB.First(&project, dep.ProjectID).Error; err != nil {
		fail(c, http.StatusNotFound, "not_found", "项目不存在")
		return
	}

	// A browser may report a not-yet-laid-out terminal (FitAddon clamps to as
	// little as 2x1). A tiny pty makes full-screen programs like vim appear hung,
	// so keep the size inside something usable.
	rows := clamp(queryInt(c, "rows", 40), 5, 200)
	cols := clamp(queryInt(c, "cols", 120), 20, 500)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	shell, err := h.Deployer.OpenShell(ctx, &project, &dep, "xterm-256color", rows, cols)
	cancel()
	if err != nil {
		logger.Warn("open shell failed", "deployment", dep.ID, "err", err)
		fail(c, http.StatusBadGateway, "shell_failed", "无法连接虚拟机终端")
		return
	}
	defer shell.Close()

	ws, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	logger.Info("terminal opened", "deployment", dep.ID, "pr", dep.PRNumber,
		"vm", dep.VMName, "user", user.Username)

	// Closing the shell unblocks the read loop below when the browser goes away.
	go func() {
		defer shell.Close()
		for {
			mt, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if mt == websocket.TextMessage {
				var ctrl struct {
					Type string `json:"type"`
					Rows uint16 `json:"rows"`
					Cols uint16 `json:"cols"`
				}
				if json.Unmarshal(data, &ctrl) == nil && ctrl.Type == "resize" && ctrl.Rows > 0 && ctrl.Cols > 0 {
					_ = shell.Resize(int(ctrl.Rows), int(ctrl.Cols))
					continue
				}
			}
			if _, err := shell.Write(data); err != nil {
				return
			}
		}
	}()

	buf := make([]byte, 8<<10)
	for {
		n, err := shell.Read(buf)
		if n > 0 {
			if werr := ws.WriteMessage(websocket.BinaryMessage, buf[:n]); werr != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
}

// terminalUser authenticates a WebSocket handshake from the query token or a
// bearer header.
func (h *Handler) terminalUser(c *gin.Context) *model.User {
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		token = strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
	}
	if token == "" {
		return nil
	}
	claims, err := auth.ParseToken(h.Cfg.JWTSecret, token)
	if err != nil {
		return nil
	}
	var user model.User
	if err := h.DB.First(&user, claims.UserID).Error; err != nil {
		return nil
	}
	return &user
}

// clamp keeps value inside [min, max].
func clamp(value, min, max int) int {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}

func queryInt(c *gin.Context, key string, def int) int {
	raw := c.Query(key)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 || v > 1000 {
		return def
	}
	return v
}
