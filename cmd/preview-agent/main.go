// Command preview-agent runs inside a preview VM. It polls the control plane for
// the desired state, applies it with docker compose, reports the outcome and
// serves a small status page.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/LinuxSuRen/preview-deployer/internal/agent"
)

var version = "dev"

func main() {
	var (
		showVersion = flag.Bool("version", false, "print version and exit")
		server      = flag.String("server", env("PREVIEW_SERVER", ""), "control plane base URL")
		agentID     = flag.String("id", env("PREVIEW_AGENT_ID", ""), "agent id (VM name)")
		token       = flag.String("token", env("PREVIEW_AGENT_TOKEN", ""), "per-environment agent token")
		web         = flag.String("web", env("PREVIEW_WEB", ":8099"), "status page listen address")
		interval    = flag.Duration("interval", 3*time.Second, "desired state poll interval")
		timeout     = flag.Duration("timeout", 20*time.Minute, "how long one apply may take")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("preview-agent %s\n", version)
		return
	}
	if *server == "" || *agentID == "" || *token == "" {
		log.Fatal("PREVIEW_SERVER / PREVIEW_AGENT_ID / PREVIEW_AGENT_TOKEN are required")
	}

	// Cloud images often run without a persistent journal, so keep our own log
	// next to the work directory: it is the only way to see why an apply failed.
	if logFile := openAgentLog(env("PREVIEW_WORKDIR", "/opt/preview")); logFile != nil {
		defer logFile.Close()
		log.SetOutput(io.MultiWriter(os.Stderr, logFile))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a := agent.New(agent.Config{
		Server: *server, AgentID: *agentID, Token: *token,
		WebAddr: *web, Interval: *interval, Timeout: *timeout,
	})

	go func() {
		if err := a.Serve(ctx); err != nil {
			log.Printf("status page stopped: %v", err)
		}
	}()

	if err := a.Run(ctx); err != nil && err != context.Canceled {
		log.Fatalf("agent stopped: %v", err)
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// openAgentLog appends to <workdir>/agent.log, truncating when it grows past a
// few megabytes so a chatty agent cannot fill the disk.
func openAgentLog(workDir string) *os.File {
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return nil
	}
	path := filepath.Join(workDir, "agent.log")
	if info, err := os.Stat(path); err == nil && info.Size() > 5<<20 {
		_ = os.Remove(path)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil
	}
	return file
}
