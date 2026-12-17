package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

// Event types emitted by the system.
const (
	EventVMCreated     = "vm.created"
	EventVMDestroyed   = "vm.destroyed"
	EventDeployStarted = "deploy.started"
	EventRedeploy      = "deploy.redeploy"
	EventDeployOK      = "deploy.succeeded"
	EventDeployFailed  = "deploy.failed"
	EventEnvDestroyed  = "environment.destroyed"
)

// Events stores lifecycle events and fans them out to webhook endpoints.
type Events struct {
	DB *gorm.DB
}

// Emit persists an event and delivers it to matching endpoints.
func (e *Events) Emit(evType string, projectID, deploymentID *uint, message string, payload any) {
	raw, _ := json.Marshal(payload)
	ev := model.Event{
		Type: evType, ProjectID: projectID, DeploymentID: deploymentID,
		Message: message, Payload: string(raw),
	}
	if err := e.DB.Create(&ev).Error; err != nil {
		logger.Error("persist event failed", "type", evType, "err", err)
	}
	var endpoints []model.WebhookEndpoint
	if err := e.DB.Where("enabled = ?", true).Find(&endpoints).Error; err != nil {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"event":         evType,
		"message":       message,
		"project_id":    projectID,
		"deployment_id": deploymentID,
		"payload":       payload,
		"sent_at":       time.Now().UTC(),
	})
	for _, ep := range endpoints {
		if !endpointMatches(ep.Events, evType) {
			continue
		}
		go deliver(ep, evType, body)
	}
}

func endpointMatches(events, evType string) bool {
	events = strings.TrimSpace(events)
	if events == "" || events == "*" {
		return true
	}
	for _, item := range strings.Split(events, ",") {
		if strings.TrimSpace(item) == evType {
			return true
		}
	}
	return false
}

func deliver(ep model.WebhookEndpoint, evType string, body []byte) {
	req, err := httpNewRequest(ep.URL, body)
	if err != nil {
		logger.Warn("webhook request build failed", "url", ep.URL, "err", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Preview-Event", evType)
	if ep.Secret != "" {
		mac := hmac.New(sha256.New, []byte(ep.Secret))
		mac.Write(body)
		req.Header.Set("X-Preview-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := webhookClient.Do(req)
	if err != nil {
		logger.Warn("webhook delivery failed", "url", ep.URL, "err", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		logger.Warn("webhook rejected", "url", ep.URL, "status", resp.StatusCode)
	}
}
