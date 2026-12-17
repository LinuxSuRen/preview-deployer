package agent

import (
	"context"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"time"
)

const pageTemplate = `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>预览环境 agent</title>
  <style>
    body { font-family: system-ui, sans-serif; margin: 0; padding: 24px; background: #0f172a; color: #e2e8f0; }
    h1 { font-size: 18px; margin: 0 0 16px; }
    .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 12px; margin-bottom: 20px; }
    .card { background: #1e293b; border-radius: 8px; padding: 14px 16px; }
    .card .k { font-size: 12px; color: #94a3b8; margin-bottom: 6px; }
    .card .v { font-size: 16px; word-break: break-all; }
    .ok { color: #4ade80; } .bad { color: #f87171; } .warn { color: #fbbf24; }
    pre { background: #1e293b; padding: 12px; border-radius: 8px; overflow: auto; font-size: 12px; }
    .muted { color: #94a3b8; font-size: 12px; }
  </style>
</head>
<body>
  <h1>预览环境 agent · {{.AgentID}}</h1>
  <div class="grid">
    <div class="card"><div class="k">服务端</div><div class="v">{{if .Server}}<span class="ok">已连接</span>{{else}}<span class="bad">不可达</span>{{end}}</div></div>
    <div class="card"><div class="k">阶段</div><div class="v">{{.Phase}}</div></div>
    <div class="card"><div class="k">期望 / 已应用 revision</div><div class="v">{{.Revision}} / {{.Applied}}</div></div>
    <div class="card"><div class="k">镜像引用</div><div class="v">{{.Ref}}</div></div>
    <div class="card"><div class="k">更新时间</div><div class="v">{{.Updated}}</div></div>
  </div>
  <h1>状态说明</h1>
  <pre>{{.Message}}</pre>
  <h1>容器</h1>
  <pre>{{.Containers}}</pre>
  <p class="muted">每 5 秒自动刷新 · agent 每 {{.Interval}} 拉取一次期望状态</p>
</body>
</html>`

// Serve starts the agent status page. It is meant for operators only: it exposes
// phases and container output but no secrets.
func (a *Agent) Serve(ctx context.Context) error {
	tmpl := template.Must(template.New("page").Parse(pageTemplate))
	mux := http.NewServeMux()
	mux.HandleFunc("/status.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(a.Status())
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		status := a.Status()
		data := map[string]any{
			"AgentID":    a.cfg.AgentID,
			"Server":     status.Server,
			"Phase":      status.Phase,
			"Revision":   status.Revision,
			"Applied":    status.Applied,
			"Ref":        status.Ref,
			"Message":    status.Message,
			"Updated":    status.UpdatedAt.Format("2006-01-02 15:04:05"),
			"Containers": a.Containers(r.Context()),
			"Interval":   a.cfg.Interval,
		}
		if err := tmpl.Execute(w, data); err != nil {
			log.Printf("render page: %v", err)
		}
	})
	server := &http.Server{Addr: a.cfg.WebAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	log.Printf("agent status page on %s", a.cfg.WebAddr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
