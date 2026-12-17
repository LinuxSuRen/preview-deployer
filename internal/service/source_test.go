package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"testing"

	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

func buildTarball(t *testing.T, files map[string]string) io.Reader {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("header: %v", err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gz: %v", err)
	}
	return bytes.NewReader(buf.Bytes())
}

func readArchive(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	defer gz.Close()
	out := map[string]string{}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		body, _ := io.ReadAll(tr)
		out[hdr.Name] = string(body)
	}
	return out
}

func TestExtractSubtreeKeepsOnlyTheComposeDirectory(t *testing.T) {
	archive := buildTarball(t, map[string]string{
		"owner-repo-abc/server/deploy/docker-compose.yml":       "services: {}",
		"owner-repo-abc/server/deploy/mosquitto/mosquitto.conf": "allow_anonymous true",
		"owner-repo-abc/server/deploy/migrations/001_init.sql":  "select 1;",
		"owner-repo-abc/server/docker-compose.yml":              "outside",
		"owner-repo-abc/README.md":                              "root file",
	})
	raw, err := extractSubtree(archive, "server/deploy")
	if err != nil {
		t.Fatalf("extractSubtree: %v", err)
	}
	got := readArchive(t, raw)
	want := map[string]string{
		"docker-compose.yml":       "services: {}",
		"mosquitto/mosquitto.conf": "allow_anonymous true",
		"migrations/001_init.sql":  "select 1;",
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	for name, content := range want {
		if got[name] != content {
			t.Fatalf("%s = %q, want %q", name, got[name], content)
		}
	}
}

func TestExtractSubtreeAtRepoRootKeepsEverything(t *testing.T) {
	archive := buildTarball(t, map[string]string{
		"owner-repo-abc/docker-compose.yml": "services: {}",
		"owner-repo-abc/conf/app.conf":      "x=1",
	})
	raw, err := extractSubtree(archive, "")
	if err != nil {
		t.Fatalf("extractSubtree: %v", err)
	}
	got := readArchive(t, raw)
	if len(got) != 2 || got["conf/app.conf"] != "x=1" {
		t.Fatalf("entries = %v", got)
	}
}

func TestComposeDir(t *testing.T) {
	if got := composeDir(&model.Project{ComposeFile: "server/deploy/docker-compose.yml"}); got != "server/deploy" {
		t.Fatalf("composeDir = %q", got)
	}
	if got := composeDir(&model.Project{ComposeFile: "docker-compose.yml"}); got != "" {
		t.Fatalf("composeDir at root = %q", got)
	}
	if got := composeDir(&model.Project{}); got != "" {
		t.Fatalf("composeDir default = %q", got)
	}
}
