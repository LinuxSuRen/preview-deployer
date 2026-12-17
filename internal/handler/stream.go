package handler

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// DeploymentStream is a Server-Sent Events stream that fires whenever the
// deployment table changes. It sends a signal, not the rows: the browser keeps
// its own filters and pagination and refetches them, so the stream cannot drift
// from what the list endpoints return.
func (h *Handler) DeploymentStream(c *gin.Context) {
	if h.terminalUser(c) == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录", "code": "unauthorized"})
		return
	}
	changes, unsubscribe := h.Watcher.Subscribe()
	defer unsubscribe()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	// Tell nginx and friends not to buffer the stream.
	c.Header("X-Accel-Buffering", "no")

	send := func(event, data string) bool {
		if _, err := fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, data); err != nil {
			return false
		}
		c.Writer.Flush()
		return true
	}
	if !send("ready", `{"ok":true}`) {
		return
	}

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-changes:
			if !send("changed", `{}`) {
				return
			}
		case <-heartbeat.C:
			// A comment keeps proxies and the browser from timing the stream out.
			if _, err := fmt.Fprintf(c.Writer, ": ping\n\n"); err != nil {
				return
			}
			c.Writer.Flush()
		}
	}
}
