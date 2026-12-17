package service

import (
	"testing"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

func TestDecidePollAction(t *testing.T) {
	dep := func(sha, status string) *model.Deployment {
		return &model.Deployment{HeadSHA: sha, Status: status}
	}
	cases := []struct {
		name      string
		dep       *model.Deployment
		headSHA   string
		satisfied bool
		want      pollAction
	}{
		{"new PR with labels", nil, "aaa", true, pollDeploy},
		{"new PR without labels", nil, "aaa", false, pollSkip},
		{"already healthy on same commit", dep("aaa", model.StatusHealthy), "aaa", true, pollSkip},
		{"new commit on healthy env", dep("aaa", model.StatusHealthy), "bbb", true, pollDeploy},
		{"provisioning is never stomped", dep("aaa", model.StatusProvisioning), "bbb", true, pollSkip},
		{"deploying is never stomped", dep("aaa", model.StatusDeploying), "bbb", true, pollSkip},
		{"destroying is never stomped", dep("aaa", model.StatusDestroying), "aaa", true, pollSkip},
		{"failed on same commit is not retried every interval", dep("aaa", model.StatusFailed), "aaa", true, pollSkip},
		{"failed on a new commit is retried", dep("aaa", model.StatusFailed), "bbb", true, pollDeploy},
		{"labels removed reclaims the environment", dep("aaa", model.StatusHealthy), "aaa", false, pollDestroy},
		{"labels removed while failed still reclaims", dep("aaa", model.StatusFailed), "aaa", false, pollDestroy},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := decidePollAction(tc.dep, tc.headSHA, tc.satisfied); got != tc.want {
				t.Fatalf("decidePollAction() = %v, want %v", got, tc.want)
			}
		})
	}
}
