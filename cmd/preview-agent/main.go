// Command preview-agent runs inside a preview VM. It polls the control plane for
// the desired state, applies it with docker compose, reports the outcome and
// serves a small status page.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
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
		timeout     = flag.Duration("timeout", 5*time.Minute, "how long one apply may take")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("preview-agent %s\n", version)
		return
	}
	if *server == "" || *agentID == "" || *token == "" {
		log.Fatal("PREVIEW_SERVER / PREVIEW_AGENT_ID / PREVIEW_AGENT_TOKEN are required")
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
