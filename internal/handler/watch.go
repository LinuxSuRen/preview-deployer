package handler

import (
	"context"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
)

// deploymentWatcher turns writes of the deployment table into a change signal
// for the SSE stream. It compares a cheap signature instead of hooking every
// write site, so a new mutation path cannot forget to notify.
type deploymentWatcher struct {
	db   *gorm.DB
	mu   sync.Mutex
	subs map[chan struct{}]struct{}
	sig  string
}

func newDeploymentWatcher(db *gorm.DB) *deploymentWatcher {
	return &deploymentWatcher{db: db, subs: map[chan struct{}]struct{}{}}
}

// deploymentSignature summarises the table: any insert, status change or
// re-deploy moves it.
func deploymentSignature(db *gorm.DB) string {
	var row struct {
		Count int64
		MaxID int64
		MaxUp string
	}
	db.Raw(`SELECT COUNT(*) AS count, COALESCE(MAX(id), 0) AS max_id,
		COALESCE(MAX(updated_at), '') AS max_up FROM deployments`).Scan(&row)
	return fmt.Sprintf("%d|%d|%s", row.Count, row.MaxID, row.MaxUp)
}

// Subscribe returns a channel that receives one value per change, plus a
// function that unsubscribes. The channel is buffered: a slow browser skips
// intermediate signals instead of blocking the watcher.
func (w *deploymentWatcher) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	w.mu.Lock()
	w.subs[ch] = struct{}{}
	w.mu.Unlock()
	return ch, func() {
		w.mu.Lock()
		delete(w.subs, ch)
		w.mu.Unlock()
	}
}

// Run polls the signature until ctx is cancelled.
func (w *deploymentWatcher) Run(ctx context.Context) {
	w.sig = deploymentSignature(w.db)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sig := deploymentSignature(w.db)
			if sig == w.sig {
				continue
			}
			w.sig = sig
			logger.Debug("deployment change detected", "signature", sig)
			w.broadcast()
		}
	}
}

func (w *deploymentWatcher) broadcast() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for ch := range w.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
