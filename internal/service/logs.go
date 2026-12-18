package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

// logOutputLimit caps what one request may return; the tail is what matters.
const logOutputLimit = 200 << 10

// logsScript renders the shell snippet that collects the deployment's log from
// inside the VM: the agent log, the container states and the compose logs.
func logsScript(tail int) string {
	return fmt.Sprintf(`echo '== preview-agent 日志（最近 %[1]d 行）=='
tail -n %[1]d /opt/preview/agent.log 2>/dev/null || echo '(没有 agent.log —— 该环境可能不是 agent 模式)'
echo
echo '== 容器状态 =='
if cd /opt/preview 2>/dev/null; then docker compose ps 2>&1 | head -40; else echo '(没有 /opt/preview 目录)'; fi
echo
echo '== 容器日志（最近 %[1]d 行）=='
if cd /opt/preview 2>/dev/null; then docker compose logs --no-color --tail %[1]d 2>&1 | tail -n %[1]d; else echo '(没有 /opt/preview 目录)'; fi
`, tail)
}

// DeploymentLogs reads the deployment's log from the VM over SSH.
func (d *Deployer) DeploymentLogs(ctx context.Context, project *model.Project, dep *model.Deployment, tail int) (string, bool, error) {
	if dep.SSHKeyPath == "" || dep.VMIP == "" {
		return "", false, errors.New("该环境没有可登录的虚拟机")
	}
	if tail <= 0 {
		tail = 200
	}
	if tail > 2000 {
		tail = 2000
	}
	var target model.Target
	if err := d.DB.First(&target, project.TargetID).Error; err != nil {
		return "", false, fmt.Errorf("target missing: %w", err)
	}
	prov, err := providerFor(target, d.Cfg.SSHKeyPath)
	if err != nil {
		return "", false, err
	}
	conn, err := prov.SSH(ctx, dep.VMName, dep.VMIP, "preview", dep.SSHKeyPath)
	if err != nil {
		return "", false, fmt.Errorf("ssh to VM: %w", err)
	}
	defer conn.Close()

	out, err := conn.Run("timeout 30 bash -c " + shellQuote(logsScript(tail)))
	if err != nil {
		// A failed command still carries the output that was produced.
		if out == "" {
			return "", false, fmt.Errorf("读取日志失败: %w", err)
		}
	}
	truncated := false
	if len(out) > logOutputLimit {
		out = out[len(out)-logOutputLimit:]
		truncated = true
	}
	return out, truncated, nil
}
