package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LinuxSuRen/preview-deployer/internal/config"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

func TestImageTagUsesPRNumberAndShortSHA(t *testing.T) {
	d := &Deployer{}
	project := &model.Project{ImageTagTemplate: "pr-{number}-{sha}"}
	got := d.imageTag(project, PREvent{Number: 42, HeadSHA: "0123456789abcdef"})
	if want := "pr-42-01234567"; got != want {
		t.Fatalf("imageRef = %q, want %q", got, want)
	}
}

func TestImageTagDefaultTemplate(t *testing.T) {
	d := &Deployer{}
	project := &model.Project{}
	got := d.imageTag(project, PREvent{Number: 7, HeadSHA: "deadbeefcafe"})
	if want := "pr-7-deadbeef"; got != want {
		t.Fatalf("imageRef = %q, want %q", got, want)
	}
}

func TestEndpointMatches(t *testing.T) {
	if !endpointMatches("*", EventVMCreated) {
		t.Fatal("wildcard should match")
	}
	if !endpointMatches("", EventVMCreated) {
		t.Fatal("empty list should match everything")
	}
	if !endpointMatches("deploy.succeeded, vm.destroyed", EventVMDestroyed) {
		t.Fatal("comma list should match")
	}
	if endpointMatches("deploy.succeeded", EventVMDestroyed) {
		t.Fatal("unlisted event must not match")
	}
}

func TestAptMirrorBlock(t *testing.T) {
	if got := aptMirrorBlock(""); got != "" {
		t.Fatalf("empty mirror should keep image defaults, got %q", got)
	}
	got := aptMirrorBlock("https://mirrors.aliyun.com/ubuntu-ports")
	want := "apt:\n  primary:\n    - arches: [default]\n      uri: https://mirrors.aliyun.com/ubuntu-ports\n"
	if got != want {
		t.Fatalf("aptMirrorBlock = %q, want %q", got, want)
	}
}

func TestCloudInitUsesEnvironmentKeyAndRebuildsIdentity(t *testing.T) {
	d := &Deployer{Cfg: &config.Config{}}
	pub := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITESTKEY preview-deployer"
	userData, metaData, err := d.cloudInit("demo-pr-7", pub, nil, &model.Project{}, "")
	if err != nil {
		t.Fatalf("cloudInit: %v", err)
	}
	for _, want := range []string{
		"hostname: demo-pr-7",
		pub,                              // the per-environment public key is injected
		"ssh_pwauth: false",              // no password login
		"systemd-machine-id-setup",       // identity rebuilt per instance
		"rm -f /etc/machine-id",          // ...including the DUID source
		"/etc/preview-deployer-identity", // ...exactly once per instance
		"docker-compose-v2",
	} {
		if !strings.Contains(userData, want) {
			t.Fatalf("user-data missing %q:\n%s", want, userData)
		}
	}
	if !strings.Contains(metaData, "instance-id: demo-pr-7") {
		t.Fatalf("meta-data missing instance-id: %q", metaData)
	}
}

func TestFailedCommentBodyExplainsReason(t *testing.T) {
	dep := &model.Deployment{
		PRNumber: 7, VMName: "demo-pr-7", HeadSHA: "0123456789abcdef",
		ImageRef: "ghcr.io/acme/app:pr-7-01234567", HealthURL: "http://10.0.0.7:8080/healthz",
	}
	body := failedCommentBody(dep, "docker compose up: unauthorized")
	for _, want := range []string{
		"预览环境部署失败",
		"docker compose up: unauthorized",
		"01234567",
		"ghcr.io/acme/app:pr-7-01234567",
		"demo-pr-7",
		"http://10.0.0.7:8080/healthz",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("failure comment missing %q:\n%s", want, body)
		}
	}
}

func TestFailedCommentBodyTruncatesLongReason(t *testing.T) {
	dep := &model.Deployment{PRNumber: 7, HeadSHA: "0123456789abcdef"}
	body := failedCommentBody(dep, strings.Repeat("x", 5000))
	if len(body) > 2000 {
		t.Fatalf("comment should be truncated, got %d bytes", len(body))
	}
}

func TestDestroyedCommentBodyCarriesReason(t *testing.T) {
	dep := &model.Deployment{PRNumber: 7, VMName: "demo-pr-7"}
	body := destroyedCommentBody(dep, "PR 不再满足触发标签")
	for _, want := range []string{"已回收", "demo-pr-7", "原因", "PR 不再满足触发标签"} {
		if !strings.Contains(body, want) {
			t.Fatalf("destroy comment missing %q:\n%s", want, body)
		}
	}
}

func TestReadyCommentBody(t *testing.T) {
	dep := &model.Deployment{VMName: "demo-pr-7", HeadSHA: "0123456789abcdef",
		ImageRef: "ghcr.io/acme/app:pr-7-01234567", HealthURL: "http://10.0.0.7:8080/healthz"}
	body := readyCommentBody(dep)
	for _, want := range []string{"已就绪", "demo-pr-7", "http://10.0.0.7:8080/healthz", "01234567"} {
		if !strings.Contains(body, want) {
			t.Fatalf("ready comment missing %q:\n%s", want, body)
		}
	}
}

func composeTestDeployer(t *testing.T, handler http.HandlerFunc) (*Deployer, *[]string) {
	t.Helper()
	refs := make([]string, 0, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refs = append(refs, r.URL.Query().Get("ref")+"|"+r.URL.Path)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return &Deployer{GitHub: NewGitHub("", srv.URL)}, &refs
}

func TestComposeFileFallsBackToBranch(t *testing.T) {
	d, refs := composeTestDeployer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ref") == "deadbeef" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"No commit found for the ref deadbeef"}`))
			return
		}
		_, _ = w.Write([]byte("services: {}\n"))
	})
	project := &model.Project{RepoFullName: "acme/app", ComposeFile: "preview/docker-compose.yml"}
	dep := &model.Deployment{HeadSHA: "deadbeef", HeadRef: "feat/x"}

	content, label, err := d.composeFile(project, dep)
	if err != nil {
		t.Fatalf("composeFile: %v", err)
	}
	if string(content) == "" || label != "acme/app@feat/x" {
		t.Fatalf("content=%q label=%q", content, label)
	}
	if len(*refs) != 2 || !strings.HasPrefix((*refs)[0], "deadbeef|") || !strings.HasPrefix((*refs)[1], "feat/x|") {
		t.Fatalf("expected sha then branch, got %v", *refs)
	}
}

func TestComposeFileReadsFromForkRepo(t *testing.T) {
	d, refs := composeTestDeployer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("services: {}\n"))
	})
	project := &model.Project{RepoFullName: "acme/app"}
	dep := &model.Deployment{HeadSHA: "abc123", HeadRef: "feat/x", HeadRepo: "someone/app"}

	_, label, err := d.composeFile(project, dep)
	if err != nil {
		t.Fatalf("composeFile: %v", err)
	}
	if !strings.Contains(label, "someone/app@") {
		t.Fatalf("label should point at the fork, got %q", label)
	}
	if len(*refs) != 1 || !strings.Contains((*refs)[0], "/repos/someone/app/contents/") {
		t.Fatalf("request must go to the fork repository, got %v", *refs)
	}
}

func TestComposeFileMissingFileDoesNotFallBack(t *testing.T) {
	d, refs := composeTestDeployer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	})
	project := &model.Project{RepoFullName: "acme/app", ComposeFile: "preview/docker-compose.yml"}
	dep := &model.Deployment{HeadSHA: "abc123", HeadRef: "feat/x"}

	_, label, err := d.composeFile(project, dep)
	if err == nil {
		t.Fatal("a missing file must fail")
	}
	if len(*refs) != 1 {
		t.Fatalf("a missing file must not retry the branch, got %v", *refs)
	}
	msg := "fetch " + composePath(project) + " @ " + label + ": " + err.Error()
	if !strings.Contains(msg, "acme/app@feat/x(abc123)") || !strings.Contains(msg, "该 ref 上没有这个文件") {
		t.Fatalf("error should carry repo@branch(sha) and the reason, got %q", msg)
	}
}

func TestComposeFileFallbackFailureMentionsBoth(t *testing.T) {
	d, refs := composeTestDeployer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"No commit found for the ref x"}`))
	})
	project := &model.Project{RepoFullName: "acme/app"}
	dep := &model.Deployment{HeadSHA: "abc123", HeadRef: "feat/x"}

	_, _, err := d.composeFile(project, dep)
	if err == nil {
		t.Fatal("expected failure")
	}
	if len(*refs) != 2 {
		t.Fatalf("expected sha then branch attempt, got %v", *refs)
	}
	if !strings.Contains(err.Error(), "回退到分支 feat/x") {
		t.Fatalf("error should mention the failed fallback: %v", err)
	}
}

func TestCloudInitInjectsProxy(t *testing.T) {
	d := &Deployer{Cfg: &config.Config{}}
	project := &model.Project{HTTPProxy: "http://proxy.lan:3128", NoProxy: "localhost,10.0.0.0/8"}
	userData, _, err := d.cloudInit("demo-pr-8", "ssh-ed25519 AAAA test", nil, project, "")
	if err != nil {
		t.Fatalf("cloudInit: %v", err)
	}
	for _, want := range []string{
		"/etc/profile.d/99-preview-proxy.sh",
		"export HTTP_PROXY=http://proxy.lan:3128",
		"/etc/systemd/system/docker.service.d/http-proxy.conf",
		`Environment="HTTPS_PROXY=http://proxy.lan:3128"`,
		`Environment="NO_PROXY=localhost,10.0.0.0/8"`,
		"/etc/apt/apt.conf.d/99preview-proxy",
		"systemctl restart docker",
	} {
		if !strings.Contains(userData, want) {
			t.Fatalf("cloud-init missing %q", want)
		}
	}
}

func TestCloudInitWithoutProxyHasNoProxyFiles(t *testing.T) {
	d := &Deployer{Cfg: &config.Config{}}
	userData, _, err := d.cloudInit("demo-pr-9", "ssh-ed25519 AAAA test", nil, &model.Project{}, "")
	if err != nil {
		t.Fatalf("cloudInit: %v", err)
	}
	if strings.Contains(userData, "99-preview-proxy") || strings.Contains(userData, "HTTP_PROXY") {
		t.Fatal("a project without proxy must not render proxy configuration")
	}
}

func TestDesiredFingerprintCoversProxy(t *testing.T) {
	state := &DesiredState{Compose: "services: {}", Env: map[string]string{}}
	state.Fingerprint = desiredFingerprint(state)
	state.Proxy = &ProxyConfig{HTTP: "http://proxy.lan:3128"}
	if desiredFingerprint(state) == state.Fingerprint {
		t.Fatal("adding a proxy must change the fingerprint")
	}
}

func TestCloudInitInjectsImageCacheMirror(t *testing.T) {
	d := &Deployer{Cfg: &config.Config{}}
	userData, _, err := d.cloudInit("demo-cache", "ssh-ed25519 AAAA test", nil, &model.Project{}, "http://192.168.122.1:5000")
	if err != nil {
		t.Fatalf("cloudInit: %v", err)
	}
	for _, want := range []string{
		"/etc/docker/daemon.json",
		`"registry-mirrors": ["http://192.168.122.1:5000"]`,
		`"insecure-registries": ["192.168.122.1:5000"]`,
		"systemctl restart docker",
	} {
		if !strings.Contains(userData, want) {
			t.Fatalf("cloud-init missing %q", want)
		}
	}
}

func TestCloudInitWithoutImageCacheHasNoDaemonJSON(t *testing.T) {
	d := &Deployer{Cfg: &config.Config{}}
	userData, _, err := d.cloudInit("demo-nocache", "ssh-ed25519 AAAA test", nil, &model.Project{}, "")
	if err != nil {
		t.Fatalf("cloudInit: %v", err)
	}
	if strings.Contains(userData, "daemon.json") || strings.Contains(userData, "registry-mirrors") {
		t.Fatal("a disabled cache must not touch the docker daemon configuration")
	}
}

func TestImageCacheMirrorNormalisesAddress(t *testing.T) {
	d := &Deployer{Cfg: &config.Config{ImageCacheAddr: "192.168.122.1"}}
	if got := d.ImageCacheMirror(); got != "http://192.168.122.1:5000" {
		t.Fatalf("mirror = %q", got)
	}
	d.Cfg.ImageCacheAddr = "127.0.0.1:5005"
	if got := d.ImageCacheMirror(); got != "http://127.0.0.1:5005" {
		t.Fatalf("mirror = %q", got)
	}
	d.Cfg.ImageCacheAddr = ""
	if got := d.ImageCacheMirror(); got != "" {
		t.Fatalf("mirror = %q", got)
	}
}

func TestTagEventUsesTheTagAsImageTag(t *testing.T) {
	d := &Deployer{Cfg: &config.Config{}}
	ev := PREvent{Tag: "v1.2.3", HeadRef: "v1.2.3", HeadSHA: "abcdef123456"}
	if got := ev.RefKey(); got != "tag:v1.2.3" {
		t.Fatalf("ref key = %q", got)
	}
	if got := ev.Source(); got != model.SourceTag {
		t.Fatalf("source = %q", got)
	}
	if got := d.imageTag(&model.Project{}, ev); got != "v1.2.3" {
		t.Fatalf("image tag = %q", got)
	}
	// A template that mentions {tag} is honoured.
	custom := &model.Project{ImageTagTemplate: "release-{tag}-{sha}"}
	if got := d.imageTag(custom, ev); got != "release-v1.2.3-abcdef12" {
		t.Fatalf("custom image tag = %q", got)
	}
	// A PR only template cannot express a release, so the tag name wins.
	prOnly := &model.Project{ImageTagTemplate: "pr-{number}-{sha}"}
	if got := d.imageTag(prOnly, ev); got != "v1.2.3" {
		t.Fatalf("pr-template image tag = %q", got)
	}
}

func TestImageTagForTagDeployment(t *testing.T) {
	d := &Deployer{Cfg: &config.Config{}}
	dep := &model.Deployment{Source: model.SourceTag, HeadRef: "v2.0.0", HeadSHA: "deadbeefcafe"}
	if got := d.imageTagFor(&model.Project{}, dep); got != "v2.0.0" {
		t.Fatalf("tag image ref = %q", got)
	}
	pr := &model.Deployment{Source: model.SourcePR, PRNumber: 12, HeadSHA: "e2138026cafe"}
	if got := d.imageTagFor(&model.Project{}, pr); got != "pr-12-e2138026" {
		t.Fatalf("pr image ref = %q", got)
	}
	if got := vmNameFor(&model.Project{RepoFullName: "a/b"}, PREvent{Tag: "v2.0.0"}); got != "a-b-tag-v2-0-0" {
		t.Fatalf("tag vm name = %q", got)
	}
}
