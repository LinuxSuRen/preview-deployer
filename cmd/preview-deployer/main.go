// Command preview-deployer runs the PR preview environment controller.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
	"github.com/LinuxSuRen/preview-deployer/internal/db"
	"github.com/LinuxSuRen/preview-deployer/internal/handler"
	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/service"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Printf("preview-deployer %s (%s, %s)\n", version, commit, date)
		return
	}

	logger.Init(os.Getenv("LOG_LEVEL"))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("load config failed", "err", err)
		os.Exit(1)
	}
	gdb, err := db.Open(cfg.DBPath)
	if err != nil {
		logger.Error("open database failed", "err", err)
		os.Exit(1)
	}
	if err := service.EnsureAdmin(gdb, cfg); err != nil {
		logger.Error("bootstrap admin failed", "err", err)
		os.Exit(1)
	}

	if err := service.LoadOutboundProxy(gdb); err != nil {
		logger.Warn("outbound proxy setting is invalid, falling back to the environment", "err", err)
	}
	gh := service.NewGitHub(cfg.GitHubToken, cfg.GitHubAPIBase)
	events := &service.Events{DB: gdb}
	deployer := service.NewDeployer(gdb, cfg, gh, events)
	poller := service.NewPoller(gdb, cfg, gh, deployer)
	h := handler.New(gdb, cfg, deployer, events, poller)

	// Polling is the fallback for installations that GitHub cannot reach (a LAN
	// service receives no webhooks). Cancelled together with the HTTP server.
	bgCtx, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()
	poller.Start(bgCtx)
	go h.Watcher.Run(bgCtx)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler.NewRouter(h, cfg),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		logger.Info("preview-deployer started", "addr", cfg.HTTPAddr, "version", version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("listen failed", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	stopBackground()
	logger.Info("preview-deployer stopped")
}
